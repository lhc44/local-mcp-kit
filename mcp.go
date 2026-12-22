package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
)

const (
	modernVersion   = "2026-07-28"
	legacyVersion   = "2025-11-25"
	maxRunningCalls = 4
)

var legacyVersions = []string{legacyVersion, "2025-06-18", "2025-03-26", "2024-11-05"}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type inFlightCall struct {
	cancel    context.CancelFunc
	cancelled bool
}

type toolDefinition struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	InputSchema jsonSchema `json:"inputSchema"`
}

type jsonSchema struct {
	Type                 string                     `json:"type"`
	Properties           map[string]parameterSchema `json:"properties"`
	Required             []string                   `json:"required,omitempty"`
	AdditionalProperties bool                       `json:"additionalProperties"`
}

type parameterSchema struct {
	Type        string                     `json:"type"`
	Description string                     `json:"description,omitempty"`
	Default     json.RawMessage            `json:"default,omitempty"`
	Properties  map[string]parameterSchema `json:"properties,omitempty"`
	Required    []string                   `json:"required,omitempty"`
	Items       *parameterSchema           `json:"items,omitempty"`
}

func definition(name, description string, inputs map[string]Parameter) toolDefinition {
	schema := jsonSchema{Type: "object", Properties: make(map[string]parameterSchema)}
	for name, parameter := range inputs {
		schema.Properties[name] = parameterSchema{Type: parameter.Type, Description: parameter.Description, Default: parameter.Default}
		if !parameter.Optional {
			schema.Required = append(schema.Required, name)
		}
	}
	slices.Sort(schema.Required)
	return toolDefinition{Name: name, Description: description, InputSchema: schema}
}

func (c Catalog) definitions() []toolDefinition {
	list := make([]toolDefinition, 0, len(c.tools)+len(c.flows))
	for _, tool := range c.config.Tools {
		if !c.published(tool.Name) {
			continue
		}
		list = append(list, definition(tool.Name, tool.Description, tool.Inputs))
	}
	for _, flow := range c.config.Flows {
		if flow.LocalOnly {
			continue
		}
		list = append(list, definition(flow.Name, flow.Description, flow.Inputs))
	}
	if c.config.aiQueriesEnabled() {
		for _, tool := range aiMCPTools {
			list = append(list, tool)
		}
	}
	slices.SortFunc(list, func(a, b toolDefinition) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	return list
}

type mcpSession struct {
	catalogPath       string
	ctx               context.Context
	cancel            context.CancelFunc
	out               io.Writer
	stderr            io.Writer
	logErrOnce        sync.Once
	outMu             sync.Mutex
	writeErr          error
	pending           map[string]*inFlightCall
	pendingMu         sync.Mutex
	workers           sync.WaitGroup
	legacyInit        string
	legacyReady       bool
	toolWatchStarted  bool
	legacyToolChanges bool
	subscriptions     map[string]toolSubscription
}

func serve(ctx context.Context, catalogPath string, in io.Reader, out, stderr io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	s := mcpSession{catalogPath: catalogPath, ctx: ctx, cancel: cancel, out: out, stderr: stderr, pending: make(map[string]*inFlightCall)}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), maxFile)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) != 0 {
			s.receive(line)
		}
		if ctx.Err() != nil {
			break
		}
	}
	cancel()
	s.workers.Wait()
	return errors.Join(scanner.Err(), s.writeErr)
}

func (s *mcpSession) reply(trace *mcpTrace, id json.RawMessage, result any, e *rpcError) {
	payload, err := s.writeFrame(trace, rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: e})
	status := "success"
	var code *int
	if err != nil {
		status = "transport-error"
	} else if e != nil {
		status, code = "error", &e.Code
	} else if fields, ok := result.(map[string]any); ok && fields["isError"] == true {
		status = "error"
	}
	s.finishTrace(trace, status, code, payload)
}

func (s *mcpSession) writeFrame(trace *mcpTrace, message any) ([]byte, error) {
	var payload bytes.Buffer
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if s.writeErr != nil {
		return nil, s.writeErr
	}
	writer := s.out
	if trace != nil && !trace.summaryOnly && trace.settings.Mode == "payloads" {
		writer = io.MultiWriter(s.out, &payload)
	}
	err := writeJSON(writer, message, false)
	s.writeErr = err
	if err != nil {
		s.cancel()
	}
	return payload.Bytes(), err
}

func (s *mcpSession) replyError(trace *mcpTrace, id json.RawMessage, code int, message string) {
	s.reply(trace, id, nil, &rpcError{Code: code, Message: message})
}

func requestKey(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", false
	}
	if raw[0] == '"' {
		var name string
		if json.Unmarshal(raw, &name) == nil {
			return "s:" + name, true
		}
	}
	var n json.Number
	if (raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9')) && json.Unmarshal(raw, &n) == nil {
		if !bytes.ContainsAny(raw, ".eE") {
			return "n:" + n.String(), true
		}
	}
	return "", false
}

func (s *mcpSession) receive(line []byte) {
	trace := s.beginTrace(line)
	if !json.Valid(line) {
		s.replyError(trace, nil, -32700, "Parse error")
		return
	}
	var req rpcRequest
	if json.Unmarshal(line, &req) != nil || req.JSONRPC != "2.0" || req.Method == "" {
		s.replyError(trace, nil, -32600, "Invalid Request")
		return
	}
	trace.describe(req)
	if len(req.ID) == 0 {
		s.notification(req)
		s.finishTrace(trace, "notification", nil, nil)
		return
	}
	key, ok := requestKey(req.ID)
	if !ok {
		s.replyError(trace, nil, -32600, "Invalid request ID")
		return
	}
	var params map[string]json.RawMessage
	if len(req.Params) > 0 && (req.Params[0] != '{' || json.Unmarshal(req.Params, &params) != nil) {
		s.replyError(trace, req.ID, -32602, "params must be an object")
		return
	}
	var meta map[string]json.RawMessage
	if raw := params["_meta"]; len(raw) > 0 && (raw[0] != '{' || json.Unmarshal(raw, &meta) != nil) {
		s.replyError(trace, req.ID, -32602, "_meta must be an object")
		return
	}
	info := map[string]string{"name": "local-mcp-kit", "version": version}
	capabilities := map[string]any{"tools": map[string]bool{"listChanged": true}, "prompts": struct{}{}, "resources": struct{}{}}
	supported := append([]string{modernVersion}, legacyVersions...)
	metaVersion := meta["io.modelcontextprotocol/protocolVersion"]
	modern := len(metaVersion) > 0 || req.Method == "server/discover"
	if modern {
		var requested string
		if len(metaVersion) > 0 && (json.Unmarshal(metaVersion, &requested) != nil || requested == "") {
			s.replyError(trace, req.ID, -32602, "invalid MCP protocol version")
			return
		}
		if requested != modernVersion && (requested != "" || req.Method != "server/discover") {
			s.reply(trace, req.ID, nil, &rpcError{
				Code: -32022, Message: "Unsupported protocol version",
				Data: map[string]any{"supported": supported, "requested": requested},
			})
			return
		}
	}
	if req.Method == "server/discover" {
		result := map[string]any{
			"supportedVersions": supported,
			"capabilities":      capabilities,
			"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": info},
		}
		addMCPCacheHints(result)
		s.reply(trace, req.ID, complete(true, result), nil)
		return
	}
	if req.Method == "initialize" && !modern {
		var requested string
		if json.Unmarshal(params["protocolVersion"], &requested) != nil || requested == "" || s.legacyInit != "" {
			s.replyError(trace, req.ID, -32602, "invalid or repeated initialize")
			return
		}
		if !slices.Contains(legacyVersions, requested) {
			requested = legacyVersion
		}
		s.legacyInit = requested
		s.reply(trace, req.ID, map[string]any{"protocolVersion": requested, "capabilities": capabilities, "serverInfo": info}, nil)
		return
	}
	if !modern && !s.legacyReady && req.Method != "ping" {
		s.replyError(trace, req.ID, -32600, "Complete initialize or supply modern MCP protocol metadata")
		return
	}
	if req.Method == "ping" {
		s.reply(trace, req.ID, complete(modern, map[string]any{}), nil)
		return
	}
	if modern && req.Method == "subscriptions/listen" {
		s.listenForToolChanges(trace, req.ID, key, params["notifications"])
		return
	}
	switch req.Method {
	case "tools/list", "tools/call", "prompts/list", "prompts/get", "resources/list", "resources/read", "resources/templates/list":
	default:
		s.replyError(trace, req.ID, -32601, "Method not found")
		return
	}
	cfg, err := loadConfig(s.catalogPath, true)
	if err != nil {
		s.replyError(trace, req.ID, -32603, "Cannot load the local catalog: "+err.Error())
		return
	}
	catalog := newCatalog(cfg, s.catalogPath)
	var result map[string]any
	cfg.Prompts = slices.DeleteFunc(slices.Clone(cfg.Prompts), func(prompt Prompt) bool {
		return prompt.Tool != "" && !catalog.published(prompt.Tool)
	})
	switch req.Method {
	case "tools/list":
		result = map[string]any{"tools": catalog.definitions()}
	case "tools/call":
		s.call(trace, catalog, req.ID, key, params, modern)
		return
	case "prompts/list":
		result = map[string]any{"prompts": listPrompts(cfg)}
	case "prompts/get":
		result, err = promptResult(cfg, params)
		if err != nil {
			s.replyError(trace, req.ID, -32602, err.Error())
			return
		}
	case "resources/list":
		result = map[string]any{"resources": listResources(cfg)}
	case "resources/read":
		var rpcErr *rpcError
		result, rpcErr = resourceResult(cfg, params)
		if rpcErr != nil {
			if !modern && rpcErr.Message == "Resource not found" {
				rpcErr.Code = -32002
			}
			s.reply(trace, req.ID, nil, rpcErr)
			return
		}
	case "resources/templates/list":
		result = map[string]any{"resourceTemplates": []any{}}
	}
	if modern {
		switch req.Method {
		case "tools/list", "prompts/list", "resources/list", "resources/read", "resources/templates/list":
			addMCPCacheHints(result)
		}
	}
	s.reply(trace, req.ID, complete(modern, result), nil)
}

func addMCPCacheHints(result map[string]any) {
	result["ttlMs"] = 0
	result["cacheScope"] = "private"
}

func complete(modern bool, result map[string]any) map[string]any {
	if modern {
		result["resultType"] = "complete"
	}
	return result
}

func (s *mcpSession) notification(req rpcRequest) {
	switch req.Method {
	case "notifications/initialized":
		if !s.legacyReady && s.legacyInit != "" {
			s.legacyReady = true
			s.pendingMu.Lock()
			s.legacyToolChanges = true
			s.pendingMu.Unlock()
			s.startToolWatch()
		}
	case "notifications/cancelled":
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(req.Params, &params) != nil {
			return
		}
		if key, ok := requestKey(params.RequestID); ok {
			s.pendingMu.Lock()
			delete(s.subscriptions, key)
			if call := s.pending[key]; call != nil {
				call.cancelled = true
				call.cancel()
			}
			s.pendingMu.Unlock()
		}
	}
}

func (s *mcpSession) call(trace *mcpTrace, catalog Catalog, id json.RawMessage, key string, params map[string]json.RawMessage, modern bool) {
	var name string
	args := make(map[string]json.RawMessage)
	if json.Unmarshal(params["name"], &name) != nil {
		s.replyError(trace, id, -32602, "Unknown or missing tool name")
		return
	}
	_, builtin := aiMCPTools[name]
	builtin = builtin && catalog.config.aiQueriesEnabled()
	if trace != nil && (builtin || catalog.tools[name].AIColumns != nil) {
		trace.summaryOnly = true
		trace.entry.Request = ""
	}
	if !builtin && !catalog.published(name) {
		s.replyError(trace, id, -32602, "Unknown or missing tool name")
		return
	}
	if raw := params["arguments"]; len(raw) > 0 && (raw[0] != '{' || json.Unmarshal(raw, &args) != nil) {
		s.replyError(trace, id, -32602, "arguments must be an object")
		return
	}
	s.pendingMu.Lock()
	_, subscribed := s.subscriptions[key]
	if subscribed || s.pending[key] != nil || len(s.pending) >= maxRunningCalls {
		s.pendingMu.Unlock()
		s.replyError(trace, id, -32603, "Duplicate request ID or too many active calls")
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	call := &inFlightCall{cancel: cancel}
	s.pending[key] = call
	s.pendingMu.Unlock()
	structured := modern || s.legacyInit == legacyVersion || s.legacyInit == "2025-06-18"

	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		defer cancel()
		var result Result
		if builtin {
			result = catalog.callAITool(ctx, name, args)
		} else {
			result = catalog.call(withRunOptions(ctx, runOptions{source: "mcp"}), name, args)
		}
		if trace != nil {
			trace.entry.RowCount = result.rowCount
		}
		s.pendingMu.Lock()
		cancelled := call.cancelled
		delete(s.pending, key)
		s.pendingMu.Unlock()
		if cancelled || s.ctx.Err() != nil {
			s.finishTrace(trace, "cancelled", nil, nil)
			return
		}
		serialized, err := mcpToolText(result)
		if err != nil {
			s.replyError(trace, id, -32603, fmt.Sprintf("Encode result: %v", err))
			return
		}
		reply := map[string]any{
			"content": []map[string]string{{"type": "text", "text": string(serialized)}},
			"isError": result.Error != "",
		}
		if structured && !result.mysqlQuery && !result.workflowOutput {
			reply["structuredContent"] = result
		}
		s.reply(trace, id, complete(modern, reply), nil)
	}()
}

func mcpToolText(result Result) ([]byte, error) {
	if result.workflowOutput {
		return []byte(result.Stdout), nil
	}
	if !result.mysqlQuery {
		return json.Marshal(result)
	}
	// Keep the query's local shape for workflow bindings. Publish just one
	// copy of the rows in the text content supported by all protocol versions.
	var query struct {
		RowCount int             `json:"row_count"`
		Rows     json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &query); err != nil {
		return nil, err
	}
	return json.Marshal(query)
}

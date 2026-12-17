package main

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"
)

const (
	toolListChanged      = "notifications/tools/list_changed"
	subscriptionIDKey    = "io.modelcontextprotocol/subscriptionId"
	maxToolSubscriptions = 16
	toolListPollInterval = 500 * time.Millisecond
)

type toolSubscription struct {
	id     json.RawMessage
	change bool
}

func (s *mcpSession) notify(method string, params any) {
	trace := s.beginTrace(nil)
	if trace != nil {
		trace.entry.Method = method
	}
	payload, err := s.writeFrame(trace, struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{JSONRPC: "2.0", Method: method, Params: params})
	status := "notification"
	if err != nil {
		status = "transport-error"
	}
	s.finishTrace(trace, status, nil, payload)
}

func subscriptionMeta(id json.RawMessage) map[string]json.RawMessage {
	return map[string]json.RawMessage{subscriptionIDKey: id}
}

func (s *mcpSession) listenForToolChanges(trace *mcpTrace, id json.RawMessage, key string, raw json.RawMessage) {
	var filter struct {
		ToolsListChanged      bool     `json:"toolsListChanged"`
		PromptsListChanged    bool     `json:"promptsListChanged"`
		ResourcesListChanged  bool     `json:"resourcesListChanged"`
		ResourceSubscriptions []string `json:"resourceSubscriptions"`
	}
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &filter) != nil {
		s.replyError(trace, id, -32602, "notifications must be a subscription filter object")
		return
	}
	s.pendingMu.Lock()
	_, duplicate := s.subscriptions[key]
	if duplicate || s.pending[key] != nil || len(s.subscriptions) >= maxToolSubscriptions {
		s.pendingMu.Unlock()
		s.replyError(trace, id, -32603, "Duplicate request ID or too many subscriptions")
		return
	}
	if s.subscriptions == nil {
		s.subscriptions = make(map[string]toolSubscription)
	}
	accepted := make(map[string]bool)
	if filter.ToolsListChanged {
		accepted["toolsListChanged"] = true
		s.startToolWatch()
	}
	s.notify("notifications/subscriptions/acknowledged", map[string]any{
		"_meta": subscriptionMeta(id), "notifications": accepted,
	})
	s.subscriptions[key] = toolSubscription{id, filter.ToolsListChanged}
	s.pendingMu.Unlock()
	s.finishTrace(trace, "success", nil, nil)
}

// Each stdio client runs its own process. Monitor the shared catalog so a
// save from either the dashboard or the CLI reaches every connected client.
func (s *mcpSession) startToolWatch() {
	if s.toolWatchStarted {
		return
	}
	s.toolWatchStarted = true
	info, _ := os.Stat(s.catalogPath)
	last, _ := publishedToolsSnapshot(s.catalogPath)
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		ticker := time.NewTicker(toolListPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
			}
			current, err := os.Stat(s.catalogPath)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				continue
			}
			if last != "" && sameToolCatalog(info, current) {
				continue
			}
			next, err := publishedToolsSnapshot(s.catalogPath)
			if err != nil {
				continue // An invalid or partially written catalog isn't published.
			}
			info = current
			if next != last {
				last = next
				s.sendToolChanges()
			}
		}
	}()
}

func sameToolCatalog(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func publishedToolsSnapshot(path string) (string, error) {
	cfg, err := loadConfig(path, true)
	if err != nil {
		return "", err
	}
	used := make(map[string]bool)
	flows := slices.DeleteFunc(cfg.Flows, func(flow Flow) bool {
		if flow.LocalOnly {
			return true
		}
		for _, step := range flow.Steps {
			used[step.Tool] = true
		}
		return false
	})
	tools := slices.DeleteFunc(cfg.Tools, func(tool Tool) bool { return tool.LocalOnly && !used[tool.Name] })
	for i := range tools {
		tools[i].Title = "" // Local tool-library alias.
	}
	type aiSource struct {
		Name   string
		Policy *aiQueryPolicy
	}
	var aiSources []aiSource
	for _, connection := range cfg.MySQL {
		if connection.AIQuery != nil {
			aiSources = append(aiSources, aiSource{connection.Name, connection.AIQuery})
		}
	}
	data, err := json.Marshal(struct {
		Tools []Tool
		Flows []Flow
		AI    []aiSource
	}{tools, flows, aiSources})
	return string(data), err
}

func (s *mcpSession) sendToolChanges() {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.legacyToolChanges {
		s.notify(toolListChanged, nil)
	}
	for _, sub := range s.subscriptions {
		if sub.change {
			s.notify(toolListChanged, map[string]any{"_meta": subscriptionMeta(sub.id)})
		}
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	mcpLogLimit    = 100
	mcpPayloadSize = 16 << 10
)

type mcpLogSettings struct {
	Mode       string `json:"mode"`
	Generation uint64 `json:"generation"`
}

type mcpLogEntry struct {
	RowCount  *int            `json:"rowCount,omitempty"`
	At        time.Time       `json:"at"`
	ElapsedMS int64           `json:"elapsedMs"`
	Method    string          `json:"method,omitempty"`
	Target    string          `json:"target,omitempty"`
	ID        json.RawMessage `json:"id,omitempty"`
	Status    string          `json:"status"`
	RPCCode   *int            `json:"rpcCode,omitempty"`
	Request   string          `json:"request,omitempty"`
	Response  string          `json:"response,omitempty"`
}

type mcpTrace struct {
	summaryOnly bool
	settings    mcpLogSettings
	entry       mcpLogEntry
}

func mcpLogPath(catalog string) string { return catalog + ".mcp-log.json" }

func readMCPLogSettings(catalog string) (mcpLogSettings, error) {
	settings := mcpLogSettings{Mode: "summary"}
	err := readFileJSON(catalog+".mcp-log-settings.json", &settings)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err == nil && !validMCPLogMode(settings.Mode) {
		err = errors.New("invalid MCP log mode")
	}
	return settings, err
}

func validMCPLogMode(mode string) bool {
	return mode == "off" || mode == "summary" || mode == "payloads"
}

func loadMCPLog(catalog string) ([]mcpLogEntry, error) {
	data := struct {
		Entries []mcpLogEntry `json:"entries"`
	}{Entries: []mcpLogEntry{}}
	err := readFileJSON(mcpLogPath(catalog), &data)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return data.Entries, err
}

func saveMCPLog(catalog string, entries []mcpLogEntry) error {
	for {
		data, err := json.Marshal(map[string][]mcpLogEntry{"entries": entries})
		if err != nil {
			return err
		}
		if len(data)+1 <= maxFile {
			return atomicWrite(mcpLogPath(catalog), append(data, '\n'))
		}
		entries = entries[:len(entries)-1]
	}
}

func (s *mcpSession) beginTrace(line []byte) *mcpTrace {
	settings, err := readMCPLogSettings(s.catalogPath)
	if err != nil {
		s.reportLogError(err)
		return nil
	}
	if settings.Mode == "off" {
		return nil
	}
	trace := &mcpTrace{settings: settings, entry: mcpLogEntry{At: time.Now().UTC()}}
	if settings.Mode == "payloads" && len(line) != 0 {
		trace.entry.Request = mcpLogPayload(line)
	}
	return trace
}

func (s *mcpSession) reportLogError(err error) {
	s.logErrOnce.Do(func() {
		fmt.Fprintf(s.stderr, "Local MCP Kit: cannot record MCP log: %v\n", err)
	})
}

func (s *mcpSession) finishTrace(trace *mcpTrace, status string, code *int, response []byte) {
	if trace == nil {
		return
	}
	trace.entry.Status = status
	trace.entry.RPCCode = code
	trace.entry.ElapsedMS = time.Since(trace.entry.At).Milliseconds()
	if !trace.summaryOnly && trace.settings.Mode == "payloads" && len(response) > 0 {
		trace.entry.Response = mcpLogPayload(response)
	}
	err := withConfigLock(logRoot(s.catalogPath), func() error {
		settings, err := readMCPLogSettings(s.catalogPath)
		if err != nil {
			return err
		}
		// Changing capture mode or clearing the log invalidates outstanding captures.
		if settings != trace.settings {
			return nil
		}
		return appendDailyLog(s.catalogPath, "mcp", trace.entry.At, trace.entry)
	})
	if err != nil {
		s.reportLogError(err)
	}
}

func (trace *mcpTrace) describe(req rpcRequest) {
	if trace == nil {
		return
	}
	const metaLimit = 160
	if len(req.Method) <= metaLimit {
		trace.entry.Method = req.Method
	} else {
		trace.entry.Method = "（方法名过长）"
	}
	if len(req.ID) <= metaLimit {
		if _, ok := requestKey(req.ID); ok {
			trace.entry.ID = req.ID
		}
	}
	if req.Method == "tools/call" || req.Method == "prompts/get" {
		var params struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(req.Params, &params) == nil && len(params.Name) <= metaLimit {
			trace.entry.Target = params.Name
			if req.Method == "tools/call" {
				if _, builtin := aiMCPTools[params.Name]; builtin {
					trace.summaryOnly = true
					trace.entry.Request = ""
				}
			}
		}
	}
}

func mcpLogPayload(data []byte) string {
	if len(data) > 256<<10 {
		return "（报文过大，已省略）"
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if !json.Valid(data) || decoder.Decode(&value) != nil {
		return "（不是有效 JSON，已省略）"
	}
	maskMCPLogFields(value)
	safe, err := json.Marshal(value)
	if err != nil {
		return "（报文无法显示）"
	}
	if len(safe) > mcpPayloadSize {
		return strings.ToValidUTF8(string(safe[:mcpPayloadSize]), "�") + "\n（报文已截断）"
	}
	return string(safe)
}

var mcpLogKeyNormalizer = strings.NewReplacer("_", "", "-", "")

func maskMCPLogFields(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, child := range value {
			normalized := strings.ToLower(mcpLogKeyNormalizer.Replace(key))
			switch normalized {
			case "password", "passwd", "passphrase", "authorization", "proxyauthorization", "token",
				"apikey", "accesstoken", "refreshtoken", "idtoken", "clientsecret", "secret", "cookie", "setcookie", "privatekey":
				value[key] = "••••"
			default:
				maskMCPLogFields(child)
			}
		}
	case []any:
		for _, child := range value {
			maskMCPLogFields(child)
		}
	}
}

func writeMCPLogSettings(catalog string, settings mcpLogSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return atomicWrite(catalog+".mcp-log-settings.json", append(data, '\n'))
}

func (d *dashboard) mcpLog(w http.ResponseWriter, r *http.Request) {
	offset, err := logOffset(r)
	if err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	var update struct {
		Mode  string `json:"mode"`
		Clear bool   `json:"clear,omitempty"`
	}
	if r.Method == http.MethodPut {
		if err := dashboardDecode(w, r, &update); err != nil {
			dashboardError(w, http.StatusBadRequest, err)
			return
		}
		if !validMCPLogMode(update.Mode) {
			dashboardError(w, http.StatusUnprocessableEntity, errors.New("MCP 日志模式无效。"))
			return
		}
	}
	var settings mcpLogSettings
	var entries []mcpLogEntry
	var more bool
	err = withConfigLock(logRoot(d.path), func() error {
		var err error
		settings, err = readMCPLogSettings(d.path)
		if err != nil {
			return err
		}
		if r.Method == http.MethodPut && (settings.Mode != update.Mode || update.Clear) {
			settings.Mode = update.Mode
			settings.Generation++
			if err := writeMCPLogSettings(d.path, settings); err != nil {
				return err
			}
			if update.Clear {
				if err := deleteDailyLogs(d.path, "mcp", time.Time{}); err != nil {
					return err
				}
			}
		}
		if _, err := checkLogRetention(d.path, time.Now()); err != nil {
			return err
		}
		legacy, err := loadMCPLog(d.path)
		if err != nil {
			return err
		}
		entries, more, err = readDailyLogPage(d.path, "mcp", offset, legacy)
		return err
	})
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, struct {
		Mode    string        `json:"mode"`
		Entries []mcpLogEntry `json:"entries"`
		More    bool          `json:"more,omitempty"`
	}{settings.Mode, entries, more})
}

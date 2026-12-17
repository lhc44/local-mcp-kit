package main

import (
	"encoding/json"
	"errors"
	"net/http"
)

func (d *dashboard) aiQueries(w http.ResponseWriter, _ *http.Request) {
	cfg, err := loadConfig(d.path, true)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	type model struct {
		Drafts   map[string]queryDraft `json:"drafts"`
		Tools    []Tool                `json:"tools"`
		Versions []queryVersion        `json:"versions"`
		DraftRev map[string]string     `json:"draftRevisions"`
		ToolRev  map[string]string     `json:"toolRevisions"`
	}
	payload := model{Drafts: cfg.AIDrafts, Tools: make([]Tool, 0), Versions: cfg.AIQueryVersions,
		DraftRev: make(map[string]string), ToolRev: make(map[string]string)}
	for name, draft := range cfg.AIDrafts {
		payload.DraftRev[name] = valueRevision(draft)
	}
	for _, tool := range cfg.Tools {
		if tool.Kind == "mysql" {
			payload.Tools = append(payload.Tools, tool)
			payload.ToolRev[tool.Name] = valueRevision(tool)
		}
	}
	dashboardJSON(w, http.StatusOK, payload)
}

func (d *dashboard) changeAIQuery(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name      string                     `json:"name"`
		Revision  string                     `json:"revision"`
		Version   string                     `json:"version,omitempty"`
		Arguments map[string]json.RawMessage `json:"arguments,omitempty"`
	}
	if err := dashboardDecode(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	var data any = map[string]bool{"ok": true}
	var err error
	switch r.PathValue("action") {
	case "test":
		cfg, loadErr := loadConfig(d.path, false)
		if loadErr != nil {
			err = loadErr
			break
		}
		var result Result
		var revision queryToolRevision
		result, revision, err = newCatalog(cfg, d.path).testAIQueryDraft(r.Context(), input.Name, input.Revision, input.Arguments)
		if err == nil {
			data = map[string]any{"revision": revision.Revision, "result": json.RawMessage(result.Stdout), "columns": result.queryColumns}
		}
	case "publish":
		data, err = publishAIQueryDraft(r.Context(), d.path, input.Name, input.Revision, true)
	case "discard":
		err = modify(d.path, false, func(cfg *Config) error {
			if _, err := newCatalog(*cfg, d.path).getQueryDraft(input.Name, input.Revision); err != nil {
				return err
			}
			delete(cfg.AIDrafts, input.Name)
			return nil
		})
	case "rollback":
		err = rollbackAIQueryTool(d.path, input.Name, input.Revision, input.Version)
	default:
		dashboardError(w, http.StatusNotFound, errors.New("未知 AI 查询操作"))
		return
	}
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, data)
}

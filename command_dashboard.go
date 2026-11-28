package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
)

func validateCommandTool(tool Tool) error {
	if tool.Kind == "mysql" {
		return errors.New("请在开发连接中编辑 MySQL 查询。")
	}
	if err := validateEntry(tool.Name, tool.Description, tool.Inputs, map[string]bool{}); err != nil {
		return err
	}
	return tool.validate()
}

func (d *dashboard) validateTool(w http.ResponseWriter, r *http.Request) {
	var tool Tool
	if err := dashboardDecode(w, r, &tool); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateCommandTool(tool); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, tool)
}

func (d *dashboard) previewCommand(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Tool      Tool                        `json:"tool"`
		Arguments *map[string]json.RawMessage `json:"arguments,omitempty"`
	}
	if err := dashboardDecode(w, r, &request); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateCommandTool(request.Tool); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	var args map[string]json.RawMessage
	if request.Arguments != nil {
		args = *request.Arguments
	}
	plan, err := request.Tool.plan(filepath.Dir(d.path), args, request.Arguments != nil)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, plan)
}

func (d *dashboard) executables(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if len(query) > 1024 {
		dashboardError(w, http.StatusBadRequest, errors.New("路径搜索内容过长。"))
		return
	}
	dashboardJSON(w, http.StatusOK, findExecutables(query, filepath.Dir(d.path)))
}

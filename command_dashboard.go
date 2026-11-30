package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
)

func validateCommandTool(tool Tool) error {
	if tool.Kind == "mysql" {
		return errors.New("请在开发连接中编辑 MySQL 查询。")
	}
	return validateToolDefinition(tool)
}

func validateToolDefinition(tool Tool) error {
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
	if err := validateToolDefinition(tool); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	if tool.Kind == "mysql" {
		cfg, err := loadConfig(d.path, true)
		if err != nil {
			dashboardError(w, http.StatusUnprocessableEntity, err)
			return
		}
		if !slices.ContainsFunc(cfg.MySQL, func(conn MySQLConnection) bool { return conn.Name == tool.Connection }) {
			dashboardError(w, http.StatusUnprocessableEntity, errors.New("请选择当前工作区中已保存的 MySQL 连接。"))
			return
		}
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

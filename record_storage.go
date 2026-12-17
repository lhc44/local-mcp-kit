package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"time"
)

type recordFileInfo struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

func recordFile(path string) (recordFileInfo, error) {
	file := recordFileInfo{Path: path}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, err
	}
	file.Bytes = info.Size()
	return file, nil
}

func (d *dashboard) recordStorage(w http.ResponseWriter, _ *http.Request) {
	history, err := recordFile(d.path + ".history.json")
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	files := map[string]recordFileInfo{"history": history}
	if err := withConfigLock(logRoot(d.path), func() error {
		if _, err := checkLogRetention(d.path, time.Now()); err != nil {
			return err
		}
		for kind, key := range map[string]string{"mcp": "mcpLog", "sql": "sqlLog"} {
			file, err := dailyLogStorage(d.path, kind)
			if err != nil {
				return err
			}
			files[key] = file
		}
		return nil
	}); err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, files)
}

func (d *dashboard) clearHistory(w http.ResponseWriter, _ *http.Request) {
	path := d.path + ".history.json"
	if err := withConfigLock(path, func() error {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}); err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, []RunRecord{})
}

func (d *dashboard) importRecords(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("kind") {
	case "history":
		var data struct {
			Runs []RunRecord `json:"runs"`
		}
		if err := dashboardDecode(w, r, &data); err != nil || data.Runs == nil {
			dashboardError(w, http.StatusUnprocessableEntity, errors.New("请选择旧工作区的运行记录 JSON 文件。"))
			return
		}
		for _, run := range data.Runs {
			if run.At.IsZero() || run.Name == "" || run.Status == "" {
				dashboardError(w, http.StatusUnprocessableEntity, errors.New("旧运行记录包含无效的记录。"))
				return
			}
		}
		path := d.path + ".history.json"
		err = withConfigLock(path, func() error {
			runs, err := loadHistory(path)
			if err != nil {
				return err
			}
			return saveHistory(path, mergeRecords(runs, data.Runs))
		})
	case "mcpLog":
		var data struct {
			Entries []mcpLogEntry `json:"entries"`
		}
		if err := dashboardDecode(w, r, &data); err != nil || data.Entries == nil {
			dashboardError(w, http.StatusUnprocessableEntity, errors.New("请选择旧工作区的 MCP 日志 JSON 文件。"))
			return
		}
		for _, entry := range data.Entries {
			if entry.At.IsZero() || entry.Status == "" {
				dashboardError(w, http.StatusUnprocessableEntity, errors.New("旧日志包含无效的记录。"))
				return
			}
		}
		err = withConfigLock(logRoot(d.path), func() error {
			entries, err := loadMCPLog(d.path)
			if err != nil {
				return err
			}
			entries = mergeRecords(entries, data.Entries)
			slices.SortStableFunc(entries, func(a, b mcpLogEntry) int { return b.At.Compare(a.At) })
			return saveMCPLog(d.path, entries[:min(mcpLogLimit, len(entries))])
		})
	default:
		dashboardError(w, http.StatusUnprocessableEntity, errors.New("记录类型无效。"))
		return
	}
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func mergeRecords[T any](current, imported []T) []T {
	seen := make(map[string]bool, len(current)+len(imported))
	for _, record := range current {
		encoded, _ := json.Marshal(record)
		seen[string(encoded)] = true
	}
	for _, record := range imported {
		encoded, _ := json.Marshal(record)
		key := string(encoded)
		if !seen[key] {
			current = append(current, record)
			seen[key] = true
		}
	}
	return current
}

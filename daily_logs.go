package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	logDateLayout = "2006-01-02"
	logPartBytes  = 1 << 20
	logPageSize   = 100
)

type logRetention struct {
	Days int `json:"days"`
}

func logRoot(catalog string) string { return catalog + ".logs" }

func readLogRetention(catalog string) (logRetention, error) {
	settings := logRetention{Days: 30}
	err := readFileJSON(filepath.Join(logRoot(catalog), "retention.json"), &settings)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err == nil && settings.Days < 1 {
		return settings, errors.New("日志保留天数必须是正整数")
	}
	return settings, err
}

func logDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func logDirectories(catalog, kind string) ([]os.DirEntry, error) {
	dirs, err := os.ReadDir(filepath.Join(logRoot(catalog), kind))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return dirs, err
}

func logParts(dir string) ([]os.DirEntry, error) {
	all, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	parts := all[:0]
	for _, item := range all {
		name := strings.TrimSuffix(item.Name(), ".jsonl")
		if len(name) != 8 || !strings.HasSuffix(item.Name(), ".jsonl") || !item.Type().IsRegular() {
			continue
		}
		if n, err := strconv.Atoi(name); err == nil && n > 0 {
			parts = append(parts, item)
		}
	}
	return parts, nil
}

// All log writers and maintenance operations hold the workspace log lock.
func checkLogRetention(catalog string, now time.Time) (time.Time, error) {
	settings, err := readLogRetention(catalog)
	if err != nil {
		return time.Time{}, err
	}
	today := logDay(now)
	cutoff := today.AddDate(0, 0, -settings.Days)
	marker := filepath.Join(logRoot(catalog), "retention.checked")
	info, err := os.Stat(marker)
	if errors.Is(err, os.ErrNotExist) || (err == nil && logDay(info.ModTime()).Before(today)) {
		return cutoff, pruneAllLogs(catalog, cutoff)
	}
	return cutoff, err
}

func appendDailyLog(catalog, kind string, at time.Time, entry any) error {
	cutoff, err := checkLogRetention(catalog, time.Now())
	if err != nil {
		return err
	}
	if at.Before(cutoff) {
		return nil
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	dir := filepath.Join(logRoot(catalog), kind, at.UTC().Format(logDateLayout))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	parts, err := logParts(dir)
	if err != nil {
		return err
	}
	part := "00000001.jsonl"
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		part = last.Name()
		stat, err := last.Info()
		if err != nil {
			return err
		}
		if stat.Size()+int64(len(data)+1) > logPartBytes {
			n, _ := strconv.Atoi(strings.TrimSuffix(part, ".jsonl"))
			part = fmt.Sprintf("%08d.jsonl", n+1)
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, part), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	stat, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if stat.Size() != 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], stat.Size()-1); err != nil && !errors.Is(err, io.EOF) {
			f.Close()
			return err
		}
		if last[0] != '\n' {
			// Keep the next valid record separate after a partial write.
			data = append([]byte{'\n'}, data...)
		}
	}
	_, writeErr := f.Write(append(data, '\n'))
	return errors.Join(writeErr, f.Close())
}

func pruneAllLogs(catalog string, cutoff time.Time) error {
	for _, kind := range []string{"sql", "mcp"} {
		if err := deleteDailyLogs(catalog, kind, cutoff); err != nil {
			return err
		}
	}
	return atomicWrite(filepath.Join(logRoot(catalog), "retention.checked"), nil)
}

func deleteDailyLogs(catalog, kind string, cutoff time.Time) error {
	dirs, err := logDirectories(catalog, kind)
	if err != nil {
		return err
	}
	for _, item := range dirs {
		day, err := time.Parse(logDateLayout, item.Name())
		if err != nil || !item.IsDir() || (!cutoff.IsZero() && !day.Before(cutoff)) {
			continue
		}
		dir := filepath.Join(logRoot(catalog), kind, item.Name())
		parts, err := logParts(dir)
		if err != nil {
			return err
		}
		for _, part := range parts {
			if err := os.Remove(filepath.Join(dir, part.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		remaining, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(remaining) == 0 {
			if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if kind == "mcp" {
		return pruneLegacyMCPLog(catalog, cutoff)
	}
	return nil
}

func pruneLegacyMCPLog(catalog string, cutoff time.Time) error {
	path := mcpLogPath(catalog)
	if !cutoff.IsZero() {
		entries, err := loadMCPLog(catalog)
		if err != nil || len(entries) == 0 {
			return err
		}
		kept := entries[:0]
		for _, entry := range entries {
			if !entry.At.Before(cutoff) {
				kept = append(kept, entry)
			}
		}
		if len(kept) == len(entries) {
			return nil
		}
		if len(kept) != 0 {
			return saveMCPLog(catalog, kept)
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func readDailyLogPage[T any](catalog, kind string, offset int, legacy []T) ([]T, bool, error) {
	dirs, err := logDirectories(catalog, kind)
	if err != nil {
		return nil, false, err
	}
	entries := make([]T, 0, logPageSize+1)
	for d := len(dirs) - 1; d >= 0 && len(entries) <= logPageSize; d-- {
		item := dirs[d]
		if _, err := time.Parse(logDateLayout, item.Name()); err != nil || !item.IsDir() {
			continue
		}
		dir := filepath.Join(logRoot(catalog), kind, item.Name())
		parts, err := logParts(dir)
		if err != nil {
			return nil, false, err
		}
		for p := len(parts) - 1; p >= 0 && len(entries) <= logPageSize; p-- {
			data, err := os.ReadFile(filepath.Join(dir, parts[p].Name()))
			if err != nil {
				return nil, false, err
			}
			lines := bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
			for i := len(lines) - 1; i >= 0 && len(entries) <= logPageSize; i-- {
				var entry T
				if json.Unmarshal(lines[i], &entry) != nil {
					continue // A process may have stopped before completing a line.
				}
				if offset > 0 {
					offset--
					continue
				}
				entries = append(entries, entry)
			}
		}
	}
	if len(entries) <= logPageSize && offset < len(legacy) {
		entries = append(entries, legacy[offset:min(len(legacy), offset+logPageSize+1-len(entries))]...)
	}
	return entries[:min(len(entries), logPageSize)], len(entries) > logPageSize, nil
}

func dailyLogStorage(catalog, kind string) (recordFileInfo, error) {
	path := filepath.Join(logRoot(catalog), kind)
	dirs, err := logDirectories(catalog, kind)
	total := recordFileInfo{Path: path}
	if err != nil {
		return total, err
	}
	for _, item := range dirs {
		if _, err := time.Parse(logDateLayout, item.Name()); err != nil || !item.IsDir() {
			continue
		}
		parts, err := logParts(filepath.Join(path, item.Name()))
		if err != nil {
			return total, err
		}
		for _, part := range parts {
			info, err := part.Info()
			if err != nil {
				return total, err
			}
			total.Bytes += info.Size()
		}
	}
	if kind == "mcp" {
		old, err := recordFile(mcpLogPath(catalog))
		if err != nil {
			return total, err
		}
		total.Bytes += old.Bytes
	}
	return total, nil
}

func logOffset(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("offset")
	if raw == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(raw)
	if err != nil || offset < 0 {
		return 0, errors.New("日志分页位置无效")
	}
	return offset, nil
}

func (d *dashboard) logRetention(w http.ResponseWriter, r *http.Request) {
	var settings logRetention
	var err error
	if r.Method == http.MethodPut {
		if err := dashboardDecode(w, r, &settings); err != nil || settings.Days < 1 || settings.Days > 36500 {
			dashboardError(w, http.StatusBadRequest, errors.New("请输入 1 到 36500 的保留天数"))
			return
		}
		err = withConfigLock(logRoot(d.path), func() error {
			data, err := json.Marshal(settings)
			if err != nil {
				return err
			}
			if err := atomicWrite(filepath.Join(logRoot(d.path), "retention.json"), append(data, '\n')); err != nil {
				return err
			}
			return pruneAllLogs(d.path, logDay(time.Now()).AddDate(0, 0, -settings.Days))
		})
	} else {
		settings, err = readLogRetention(d.path)
	}
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, settings)
}

func (d *dashboard) deleteLogs(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Kind string `json:"kind"`
		Days int    `json:"days"`
		All  bool   `json:"all"`
	}
	if err := dashboardDecode(w, r, &request); err != nil ||
		(request.Kind != "sql" && request.Kind != "mcp" && request.Kind != "all") ||
		(!request.All && (request.Days < 1 || request.Days > 36500)) {
		dashboardError(w, http.StatusBadRequest, errors.New("请选择日志类型和要删除的日期范围"))
		return
	}
	var cutoff time.Time
	if !request.All {
		cutoff = logDay(time.Now()).AddDate(0, 0, -request.Days)
	}
	err := withConfigLock(logRoot(d.path), func() error {
		if request.Kind == "mcp" || request.Kind == "all" {
			if request.All {
				settings, err := readMCPLogSettings(d.path)
				if err != nil {
					return err
				}
				settings.Generation++
				if err := writeMCPLogSettings(d.path, settings); err != nil {
					return err
				}
			}
			if err := deleteDailyLogs(d.path, "mcp", cutoff); err != nil {
				return err
			}
		}
		if request.Kind == "sql" || request.Kind == "all" {
			return deleteDailyLogs(d.path, "sql", cutoff)
		}
		return nil
	})
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

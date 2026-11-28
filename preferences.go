package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
)

type preferences struct {
	CloseAction string `json:"closeAction"`
	DefaultMode string `json:"defaultMode"`
	Encoding    string `json:"encoding"`
}

func defaultPreferences() preferences {
	return preferences{CloseAction: "ask", DefaultMode: "cli", Encoding: ""}
}

func (p preferences) validate() error {
	if !slices.Contains([]string{"ask", "tray", "exit"}, p.CloseAction) {
		return errors.New("关闭行为无效。")
	}
	if !slices.Contains([]string{"cli", "cmd", "powershell", "pwsh", "python", "jar"}, p.DefaultMode) {
		return errors.New("默认启动方式无效。")
	}
	if !slices.Contains([]string{"", "gbk", "gb18030"}, p.Encoding) {
		return errors.New("默认输出编码无效。")
	}
	return nil
}

func preferencesPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "local-mcp-kit", "preferences.json"), nil
}

func loadPreferences(path string) (preferences, error) {
	p := defaultPreferences()
	err := readFileJSON(path, &p)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	return p, p.validate()
}

func updatePreferences(path string, update func(*preferences)) error {
	return withConfigLock(path, func() error {
		p, err := loadPreferences(path)
		if err != nil {
			p = defaultPreferences()
		}
		update(&p)
		if err := p.validate(); err != nil {
			return err
		}
		data, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return err
		}
		return atomicWrite(path, append(data, '\n'))
	})
}

func (d *dashboard) settings(w http.ResponseWriter, r *http.Request) {
	path, err := preferencesPath()
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	var p preferences
	if r.Method == http.MethodPut {
		if err := dashboardDecode(w, r, &p); err != nil {
			dashboardError(w, http.StatusBadRequest, err)
			return
		}
		if err := p.validate(); err != nil {
			dashboardError(w, http.StatusUnprocessableEntity, err)
			return
		}
		if err := updatePreferences(path, func(current *preferences) { *current = p }); err != nil {
			dashboardError(w, http.StatusInternalServerError, err)
			return
		}
	} else {
		p, err = loadPreferences(path)
		if err != nil {
			// The user can restore the defaults by saving this settings screen.
			p = defaultPreferences()
		}
	}
	dashboardJSON(w, http.StatusOK, struct {
		preferences
		Privilege string `json:"privilege,omitempty"`
		Native    bool   `json:"native"`
	}{p, processPrivilege(), d.desktopBoot != nil})
}

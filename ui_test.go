package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardCatalogAndAuthorization(t *testing.T) {
	d := dashboard{
		path: filepath.Join(t.TempDir(), "settings", "catalog.json"), token: "session-token",
		host: "127.0.0.1:9786", origin: "http://127.0.0.1:9786", runs: make(chan struct{}, 2),
		desktopBoot: make(chan string, 4),
	}
	handler := d.handler()
	request := func(method, url, token, origin string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewReader(body))
		req.Header.Set("X-Local-MCP-Key", token)
		req.Header.Set("Origin", origin)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	expect := func(result *httptest.ResponseRecorder, status int) {
		t.Helper()
		if result.Code != status {
			t.Fatalf("status %d, want %d: %s", result.Code, status, result.Body)
		}
	}
	expect(request(http.MethodGet, d.origin+"/api/catalog", "", "", nil), http.StatusUnauthorized)
	expect(request(http.MethodGet, "http://attacker.example/api/catalog", d.token, "", nil), http.StatusForbidden)
	expect(request(http.MethodPut, d.origin+"/api/catalog", d.token, "http://attacker.example", nil), http.StatusForbidden)

	bootURL := d.origin + "/api/desktop-boot"
	expect(request(http.MethodPost, bootURL, "", d.origin, []byte(`{"stage":"ready"}`)), http.StatusUnauthorized)
	expect(request(http.MethodPost, bootURL, d.token, d.origin, []byte(`{"stage":"unknown"}`)), http.StatusBadRequest)
	expect(request(http.MethodPost, bootURL, d.token, d.origin, []byte(`{"stage":"ready"}`)), http.StatusNoContent)
	select {
	case got := <-d.desktopBoot:
		if got != "ready" {
			t.Fatalf("desktop stage = %q, want ready", got)
		}
	default:
		t.Fatal("desktop startup stage was not delivered")
	}

	html := request(http.MethodGet, d.origin+"/", "", "", nil)
	expect(html, http.StatusOK)
	if !strings.Contains(html.Body.String(), "高级模式") || html.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("dashboard page or security headers missing")
	}
	initial := request(http.MethodGet, d.origin+"/api/catalog", d.token, "", nil)
	expect(initial, http.StatusOK)
	var before dashboardConfig
	if err := json.Unmarshal(initial.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{
		"config": dashboardSample("local-mcp-kit.exe"), "revision": before.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	expect(request(http.MethodPut, d.origin+"/api/catalog", d.token, d.origin, data), http.StatusOK)
	expect(request(http.MethodPut, d.origin+"/api/catalog", d.token, d.origin, data), http.StatusConflict)
	saved, err := loadConfig(d.path, false)
	if err != nil || len(saved.Tools) != 2 || len(saved.Flows) != 1 {
		t.Fatalf("sample catalog was not saved: %+v, %v", saved, err)
	}
}

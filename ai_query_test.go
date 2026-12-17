package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestAIQueryScope(t *testing.T) {
	connection := MySQLConnection{Name: "source", Database: "app", AIQuery: &aiQueryPolicy{
		Scope: "tables", Tables: []string{"allowed", "other_allowed"},
	}}
	tests := []struct {
		sql  string
		args int
		ok   bool
	}{
		{"SELECT 1", 0, true},
		{"SELECT id FROM `app`.`allowed` WHERE id = ? OR id = ?", 2, true},
		{"SELECT SUM(a.id) FROM allowed a JOIN other_allowed b ON a.id = b.id", 0, true},
		{"WITH a AS (SELECT id FROM allowed), b AS (SELECT id FROM a) SELECT * FROM b", 0, true},
		{"WITH RECURSIVE n AS (SELECT 1 AS id UNION ALL SELECT id + 1 FROM n WHERE id < 2) SELECT id FROM n", 0, true},
		{"SELECT id FROM allowed WHERE id IN (SELECT id FROM other_allowed)", 0, true},
		{"SELECT id FROM allowed UNION ALL SELECT id FROM other_allowed", 0, true},
		{"SELECT id FROM allowed;", 0, true},
		{"SELECT '?' AS marker FROM allowed WHERE id = 1", 0, true},
		{"SELECT '中文' AS name FROM allowed", 0, true},
		{"SELECT id FROM `dual`", 0, false},
		{"SELECT id FROM allowed WHERE id = ?", 0, false},
		{"SELECT id FROM private", 0, false},
		{"SELECT id FROM otherdb.allowed", 0, false},
		{"SELECT id FROM allowed WHERE id IN (SELECT id FROM private)", 0, false},
		{"SELECT id FROM allowed UNION ALL SELECT id FROM private", 0, false},
		{"WITH a AS (SELECT id FROM private) SELECT * FROM a", 0, false},
		{"WITH private AS (SELECT id FROM allowed) SELECT * FROM app.private", 0, false},
		{"WITH a AS (SELECT id FROM b), b AS (SELECT id FROM allowed) SELECT * FROM a", 0, false},
		{"SELECT id FROM allowed WHERE id IN (WITH private AS (SELECT id FROM allowed) SELECT id FROM private) UNION ALL SELECT id FROM private", 0, false},
		{"SELECT id FROM allowed; SELECT id FROM private", 0, false},
		{"SELECT id FROM allowed /*! UNION SELECT id FROM private */", 0, false},
		{"WITH a AS (SELECT id FROM allowed) DELETE FROM allowed", 0, false},
		{"SELECT id FROM allowed FOR UPDATE", 0, false},
		{"SELECT id FROM allowed INTO OUTFILE '/tmp/fixture'", 0, false},
		{"SELECT @x := id FROM allowed", 0, false},
		{"SELECT LOAD_FILE('fixture')", 0, false},
		{"SELECT GET_LOCK('test', 10)", 0, false},
		{"SELECT app.custom_function()", 0, false},
	}
	for _, test := range tests {
		t.Run(test.sql, func(t *testing.T) {
			if err := validateAIQuery(connection, test.sql, test.args); (err == nil) != test.ok {
				t.Fatalf("wanted accepted=%v, got %v", test.ok, err)
			}
		})
	}
	connection.AIQuery = &aiQueryPolicy{Scope: "database"}
	if err := validateAIQuery(connection, "SELECT id FROM app.new_table", 0); err != nil {
		t.Fatal(err)
	}
	if err := validateAIQuery(connection, "SELECT id FROM otherdb.new_table", 0); err == nil {
		t.Fatal("whole-database policy allowed another database")
	}
}

func TestAIQueryDraftPublicationAndRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "catalog.json")
	config := emptyConfig()
	config.MySQL = []MySQLConnection{{Name: "source", Host: "127.0.0.1", Database: "app", User: "reader",
		AIQuery: &aiQueryPolicy{Scope: "tables", Tables: []string{"orders"}, Publishing: "review"}}}
	if err := saveConfig(path, config); err != nil {
		t.Fatal(err)
	}
	spec := queryToolSpec{Name: "find_order", Connection: "source", Description: "Find an order",
		SQL: "SELECT id FROM orders WHERE id = ?", Inputs: map[string]Parameter{"id": {Type: "integer"}}, Bind: []string{"id"}}
	rev, err := saveAIQueryDraft(ctx, path, spec, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publishAIQueryDraft(ctx, path, spec.Name, rev.Revision, true); err == nil {
		t.Fatal("published before successful trial")
	}
	// The real trial and ColumnTypes extraction are covered by the MySQL
	// executable smoke test. Simulate its saved metadata for the state tests.
	stamp := func(columns []queryColumn) string {
		t.Helper()
		var revision string
		if err := modify(path, false, func(cfg *Config) error {
			draft := cfg.AIDrafts[spec.Name]
			draft.Test = &queryTrial{ConnectionRevision: valueRevision(cfg.MySQL[0]), Columns: columns}
			cfg.AIDrafts[spec.Name] = draft
			revision = valueRevision(draft)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return revision
	}
	columns := []queryColumn{{Name: "id", Type: "INT"}}
	tested := stamp(columns)
	if _, err := publishAIQueryDraft(ctx, path, spec.Name, tested, false); err == nil {
		t.Fatal("MCP bypassed manual review mode")
	}
	first, err := publishAIQueryDraft(ctx, path, spec.Name, tested, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := saveAIQueryDraft(ctx, path, spec, "", "stale"); err == nil {
		t.Fatal("stale tool revision accepted")
	}
	if err := modify(path, false, func(cfg *Config) error { cfg.MySQL[0].AIQuery.Publishing = "auto"; return nil }); err != nil {
		t.Fatal(err)
	}
	spec.SQL = "SELECT id FROM orders WHERE id >= ?"
	if _, err := saveAIQueryDraft(ctx, path, spec, "", first.Revision); err != nil {
		t.Fatal(err)
	}
	second, err := publishAIQueryDraft(ctx, path, spec.Name, stamp(columns), false)
	if err != nil {
		t.Fatal(err)
	}
	config, err = loadConfig(path, false)
	if err != nil || len(config.AIQueryVersions) != 1 {
		t.Fatalf("expected previous version: %v", err)
	}
	version := config.AIQueryVersions[0]
	spec.SQL = "SELECT id AS order_id FROM orders WHERE id = ?"
	if _, err := saveAIQueryDraft(ctx, path, spec, "", second.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := publishAIQueryDraft(ctx, path, spec.Name, stamp([]queryColumn{{Name: "order_id", Type: "INT"}}), false); err == nil {
		t.Fatal("automatically published an output contract change")
	}
	if err := rollbackAIQueryTool(path, spec.Name, second.Revision, version.ID); err != nil {
		t.Fatal(err)
	}
	config, err = loadConfig(path, false)
	if err != nil || config.Tools[0].SQL != version.Tool.SQL || len(config.AIQueryVersions) != 2 {
		t.Fatalf("did not restore previous tool: %+v %v", config.Tools, err)
	}
	updated := newCatalog(config, path)
	if !updated.published(spec.Name) {
		t.Fatal("restored managed query not visible")
	}
	config.MySQL[0].AIQuery = nil
	disabled := newCatalog(config, path)
	if disabled.published(spec.Name) || disabled.runTool(ctx, config.Tools[0], map[string]json.RawMessage{"id": json.RawMessage("1")}).Error == "" {
		t.Fatal("disabling permission must hide and prevent execution of the managed tool")
	}
}

func TestQuerySlotIsShared(t *testing.T) {
	c := newCatalog(emptyConfig(), filepath.Join(t.TempDir(), "catalog.json"))
	first, err := c.aiQuerySlot("source")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if next, err := c.aiQuerySlot("source"); err == nil {
		next.Close()
		t.Fatal("allowed two queries on the same connection")
	} else if !strings.Contains(err.Error(), "查询锁") {
		t.Fatal(err)
	}
}

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabaseReadOnlyGrants(t *testing.T) {
	usage := "GRANT USAGE ON *.* TO `reader`@`%`"
	selectDB := "GRANT SELECT ON `orders\\_test`.* TO `reader`@`%`"
	selectLiteral := "GRANT SELECT ON `orders_test`.* TO `reader`@`%`"
	tests := []struct {
		name    string
		grants  []string
		literal bool
		want    bool
	}{
		{"dedicated reader", []string{usage, selectDB}, false, true},
		{"wildcard schema", []string{usage, selectLiteral}, false, false},
		{"server with literal schema names", []string{usage, selectLiteral}, true, true},
		{"global file access", []string{selectDB, "GRANT FILE ON *.* TO `reader`@`%`"}, false, false},
		{"other database", []string{selectDB, "GRANT SELECT ON `other`.* TO `reader`@`%`"}, false, false},
		{"role grant", []string{selectDB, "GRANT `writer`@`%` TO `reader`@`%`"}, false, false},
		{"option to grant", []string{selectDB + " WITH GRANT OPTION"}, false, false},
		{"no database grant", []string{usage}, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := databaseReadOnlyGrants("orders_test", tc.grants, tc.literal); got != tc.want {
				t.Fatalf("databaseReadOnlyGrants = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCrossDatabaseSettingKeepsSavedPassword(t *testing.T) {
	connection := MySQLConnection{Name: "source", Host: "127.0.0.1", Database: "app", User: "reader", AIReadOnly: true}
	originalPasswordPath := connection.secretPath("catalog.json")
	connection.AICrossDatabase = true
	if connection.secretPath("catalog.json") != originalPasswordPath {
		t.Fatal("enabling cross-database queries changed the saved MySQL password location")
	}
}

func TestMySQLReadEffects(t *testing.T) {
	tests := []struct {
		query string
		mode  string
		block bool
	}{
		{"SELECT 'INTO OUTFILE', `INTO`, `LOAD_FILE` FROM reports.a", "", false},
		{"SELECT /* INTO OUTFILE */ COUNT(*) FROM reports.a", "", false},
		{"SELECT 1 -- INTO OUTFILE", "", false},
		{"SELECT 'it''s INTO OUTFILE' AS label", "NO_BACKSLASH_ESCAPES", false},
		{"SELECT 'it\\'s INTO OUTFILE' AS label", "", false},
		{"SELECT 1 INTO OUTFILE 'fixture.txt'", "", true},
		{"SELECT 1.0INTO OUTFILE 'fixture.txt'", "", true},
		{"SELECT 0xFINTO OUTFILE 'fixture.txt'", "", true},
		{"SELECT 1 INTO DUMPFILE 'fixture.txt'", "", true},
		{"SELECT 'x\\' INTO OUTFILE 'fixture.txt'", "NO_BACKSLASH_ESCAPES", true},
		{"SELECT \"x\\\" INTO OUTFILE 'fixture.txt'", "ANSI_QUOTES", true},
		{"SELECT /*! 1 INTO OUTFILE 'fixture.txt' */", "", true},
		{"SELECT /*M! 1 INTO OUTFILE 'fixture.txt' */", "", true},
		{"SELECT LOAD_FILE /* comment */ ('fixture.txt')", "", true},
		{"SELECT `GET_LOCK` ('fixture', 0)", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			if err := validateMySQLReadEffects(tc.query, tc.mode); (err != nil) != tc.block {
				t.Fatalf("want blocked = %v, got %v", tc.block, err)
			}
		})
	}
}

func TestAIQueryLimitsDefaultToUnlimited(t *testing.T) {
	connection := MySQLConnection{Name: "source", Host: "127.0.0.1", Database: "app", AIReadOnly: true}
	const parameterCount = 129
	query := "SELECT " + strings.Repeat(" ", 70<<10) + "id FROM orders WHERE id IN (" +
		strings.Repeat("?,", parameterCount-1) + "?)"
	spec := queryToolSpec{
		Name: "find_order", Connection: "source", Description: "Find an order",
		SQL: query, Inputs: map[string]Parameter{"id": {Type: "integer"}},
	}
	for range parameterCount {
		spec.Bind = append(spec.Bind, "id")
	}
	if err := validateAIQuery(connection, query, len(spec.Bind)); err != nil {
		t.Fatal(err)
	}
	if err := spec.validate(connection); err != nil {
		t.Fatalf("default limits rejected an AI draft: %v", err)
	}
	published := spec.tool()
	published.AIColumns = []queryColumn{{Name: "id", Type: "INT"}}
	if err := published.validate(); err != nil {
		t.Fatalf("catalog validation rejected an AI tool: %v", err)
	}

	originalPasswordPath := connection.secretPath("catalog.json")
	connection.AIQueryLimits = aiQueryLimits{MaxSQLBytes: len(query), MaxParameters: parameterCount}
	if err := spec.validate(connection); err != nil {
		t.Fatalf("query exactly at the configured limits was rejected: %v", err)
	}
	if path := connection.secretPath("catalog.json"); path != originalPasswordPath {
		t.Fatal("changing query limits changed the saved MySQL password location")
	}
	if err := validateAIQuery(connection, query+" ", parameterCount); err == nil {
		t.Fatal("query above the configured SQL length was accepted")
	}
	if err := validateAIQuery(connection, query, parameterCount+1); err == nil {
		t.Fatal("query above the configured parameter limit was accepted")
	}
	connection.AIQueryLimits.TimeoutSeconds = -1
	if err := connection.validate(); err == nil {
		t.Fatal("negative timeout was accepted")
	}
}

func TestAIQueryDraftPublicationAndRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "catalog.json")
	config := emptyConfig()
	config.MySQL = []MySQLConnection{{Name: "source", Host: "127.0.0.1", Database: "app", User: "reader",
		AIReadOnly: true}}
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
	first, err := publishAIQueryDraft(ctx, path, spec.Name, tested, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := saveAIQueryDraft(ctx, path, spec, "", "stale"); err == nil {
		t.Fatal("stale tool revision accepted")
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
	config.MySQL[0].AIReadOnly = false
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

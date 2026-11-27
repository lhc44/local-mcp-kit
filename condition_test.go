package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestConditionBranchAndAssert(t *testing.T) {
	cfg := emptyConfig()
	flow := Flow{
		Name: "check", Description: "Check exact decimal and choose a branch",
		Steps: []Step{
			{ID: "compare", Condition: &Condition{
				Type: "number", Left: json.RawMessage("0.30"), Op: "eq", Right: json.RawMessage("3e-1"),
			}},
			{ID: "confirm", Condition: &Condition{
				Type: "boolean", Left: json.RawMessage(`{"step":"compare","output":"json","pointer":"/pass"}`),
				Op: "eq", Right: json.RawMessage("true"), Assert: true,
			}},
		},
	}
	cfg.Flows = []Flow{flow}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	catalog := newCatalog(cfg, filepath.Join(t.TempDir(), "config.json"))
	result := catalog.call(context.Background(), "check", nil)
	if result.Error != "" || result.Stdout != `{"pass":true}` {
		t.Fatalf("%+v", result)
	}
	flow.Steps[1].Condition.Right = json.RawMessage("false")
	result = catalog.call(context.Background(), "check", nil)
	if result.ExitCode != 1 || result.Failed != "confirm" || len(result.Steps) != 1 {
		t.Fatalf("%+v", result)
	}
}

func TestWorkspaceRebasesFilesAndKeepsPATHCommands(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "tool.exe")
	parent := filepath.Dir(dir)
	tools := []Tool{
		{Kind: "cli", Target: file},
		{Kind: "cli", Target: "git"},
		{Kind: "python", Target: filepath.Join(dir, "tools", "report.py"), Runtime: "python", Cwd: dir},
		{Kind: "jar", Target: filepath.Join(parent, "external.jar")},
	}
	rebaseTools(tools, dir, dir)
	if executableReference(dir, tools[0].Target) != file || filepath.IsAbs(tools[0].Target) ||
		tools[1].Target != "git" || tools[2].Target != filepath.Join("tools", "report.py") ||
		tools[2].Cwd != "." || tools[2].Runtime != "python" || !filepath.IsAbs(tools[3].Target) {
		t.Fatalf("unexpected portable paths: %+v", tools)
	}
}

func TestMySQLConnectionRequiresLocalIPForPlaintext(t *testing.T) {
	conn := MySQLConnection{Name: "test", Host: "remote.example", Database: "local", User: "reader", LocalNoTLS: true}
	if conn.validate() == nil {
		t.Fatal("allowed plaintext remote MySQL connection")
	}
	conn.Host = "::1"
	if err := conn.validate(); err != nil {
		t.Fatal(err)
	}
}

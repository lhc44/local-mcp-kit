package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestWorkflowVariableIsLocalToEachRun(t *testing.T) {
	cfg := emptyConfig()
	flow := Flow{Name: "variable_flow", Description: "Read and set local variables",
		Inputs:    map[string]Parameter{"set": {Type: "boolean"}},
		Variables: map[string]Parameter{"count": {Type: "integer"}, "result": {Type: "integer"}},
		Steps: []Step{
			{ID: "gate", Condition: &Condition{Type: "boolean", Left: json.RawMessage(`{"input":"set"}`), Op: "eq", Right: json.RawMessage(`true`)}},
			{ID: "set_count", When: &Gate{Step: "gate", Pass: true}, Assign: &Assignment{Variable: "count", Value: json.RawMessage("7")}},
			{ID: "read_count", Assign: &Assignment{Variable: "result", Value: json.RawMessage(`{"variable":"count"}`)}},
		},
	}
	cfg.Flows = []Flow{flow}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	catalog := newCatalog(cfg, filepath.Join(t.TempDir(), "config.json"))
	first := catalog.call(context.Background(), flow.Name, map[string]json.RawMessage{"set": json.RawMessage("true")})
	second := catalog.call(context.Background(), flow.Name, map[string]json.RawMessage{"set": json.RawMessage("false")})
	if first.Error != "" || first.Stdout != "7" || second.Error != "" || second.Stdout != "0" {
		t.Fatalf("variable leaked across calls or failed to bind: first=%+v second=%+v", first, second)
	}
	flow.Steps[2].Assign.Value = json.RawMessage(`{"variable":"missing"}`)
	if err := cfg.validate(); err == nil {
		t.Fatal("unknown variable was accepted")
	}
	flow.Steps[2].Assign.Value = json.RawMessage(`{"input":"set","variable":"count"}`)
	if err := cfg.validate(); err == nil {
		t.Fatal("ambiguous variable reference was accepted")
	}
}

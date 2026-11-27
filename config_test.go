package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentCatalogUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "目录 with spaces", "catalog.json")
	const count = 8
	var workers sync.WaitGroup
	for i := range count {
		workers.Go(func() {
			err := modify(path, true, func(config *Config) error {
				config.Tools = append(config.Tools, Tool{
					Name: fmt.Sprintf("tool_%d", i), Kind: "cli", Target: "tool.exe",
					Description: "Test registrations",
				})
				return nil
			})
			if err != nil {
				t.Errorf("register tool %d: %v", i, err)
			}
		})
	}
	workers.Wait()
	config, err := loadConfig(path, false)
	if err != nil || len(config.Tools) != count {
		t.Fatalf("got %d registrations, want %d: %v", len(config.Tools), count, err)
	}
}

func TestWorkflowRejectsForwardReferences(t *testing.T) {
	inputs := map[string]Parameter{"text": {Type: "string"}}
	flow := Flow{Steps: []Step{
		{ID: "first", Tool: "echo", With: map[string]json.RawMessage{
			"text": json.RawMessage(`{"step":"second","output":"stdout"}`),
		}},
		{ID: "second", Tool: "echo"},
	}}
	err := flow.validate(map[string]Tool{"echo": {Inputs: inputs}})
	if err == nil || !strings.Contains(err.Error(), "previous step") {
		t.Fatalf("expected a forward reference error, got %v", err)
	}
}

func TestParameterValidation(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		kind string
		text string
		ok   bool
	}{
		{`9223372036854775807`, "integer", "9223372036854775807", true},
		{`9223372036854775808`, "integer", "", false},
		{`1.25e2`, "integer", "125", true},
		{`1.00000000000000001`, "integer", "", false},
		{`1.25`, "number", "1.25", true},
		{`1e99999999999`, "integer", "", false},
		{`true`, "boolean", "true", true},
		{`"true"`, "boolean", "", false},
		{`"中文 & \"quoted\""`, "string", `中文 & "quoted"`, true},
		{`"\u0000"`, "string", "", false},
	} {
		text, err := parameterText(json.RawMessage(tc.raw), tc.kind)
		if (err == nil) != tc.ok || text != tc.text {
			t.Errorf("%s as %s: got (%q, %v), want (%q, success=%v)", tc.raw, tc.kind, text, err, tc.text, tc.ok)
		}
	}
}

func TestWorkflowRejectsTruncatedBinding(t *testing.T) {
	ref := json.RawMessage(`{"step":"source","output":"stdout"}`)
	if _, err := (flowValues{outputs: map[string]Result{
		"source": {Stdout: "partial", stdoutTruncated: true},
	}}).resolve(ref); err == nil {
		t.Fatal("expected a binding error for truncated stdout")
	}
}

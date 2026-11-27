package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPromptRendering(t *testing.T) {
	cfg := emptyConfig()
	cfg.Prompts = []Prompt{{
		Name: "sample", Description: "Sample prompt", Template: "A {{input.text}} B {{input.other}}",
		Inputs: map[string]string{"text": "", "other": ""},
	}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	params := map[string]json.RawMessage{
		"name":      json.RawMessage(`"sample"`),
		"arguments": json.RawMessage(`{"text":"{{input.other}}","other":"中文"}`),
	}
	result, err := promptResult(cfg, params)
	if err != nil {
		t.Fatal(err)
	}
	text := result["messages"].([]map[string]any)[0]["content"].(map[string]string)["text"]
	if text != "A {{input.other}} B 中文" {
		t.Errorf("template evaluated its argument a second time: %s", text)
	}
	params["arguments"], _ = json.Marshal(map[string]string{"text": strings.Repeat("a", maxContextText), "other": "b"})
	if _, err := promptResult(cfg, params); err == nil {
		t.Fatal("expanded an oversized prompt")
	}
	params["arguments"] = json.RawMessage(`{"text":1,"other":"b"}`)
	if _, err := promptResult(cfg, params); err == nil {
		t.Fatal("accepted non-string prompt argument")
	}
}

func TestResourcesRequireRegisteredURIAndValidText(t *testing.T) {
	cfg := emptyConfig()
	cfg.Resources = []Resource{{Name: "notes", Description: "Project notes", MIMEType: "application/json", Text: "{}"}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	for _, uri := range []string{"file:///etc/passwd", "local-mcp-kit://resource/notes/../other"} {
		encoded, _ := json.Marshal(uri)
		if _, e := resourceResult(cfg, map[string]json.RawMessage{"uri": encoded}); e == nil {
			t.Fatalf("read unregistered URI %s", uri)
		}
	}
	cfg.Resources[0].Text = "not json"
	if err := cfg.validate(); err == nil {
		t.Fatal("allowed invalid JSON resource")
	}
}

func TestStatsConcurrentUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	const calls = 30
	var workers sync.WaitGroup
	for i := range calls {
		workers.Go(func() {
			if err := recordStats(path, "text_pipeline", 3*time.Millisecond, i%2 == 0); err != nil {
				t.Errorf("record stats: %v", err)
			}
		})
	}
	workers.Wait()
	stats, err := loadStats(path)
	if err != nil {
		t.Fatal(err)
	}
	result := stats.Items["text_pipeline"]
	if result.Calls != calls || result.Succeeded != calls/2 || result.Failed != calls/2 || result.TotalMS != 3*calls {
		t.Fatalf("unexpected aggregate: %+v", result)
	}
	if result != stats.Totals {
		t.Fatalf("aggregate does not match entry: %+v", stats.Totals)
	}
}

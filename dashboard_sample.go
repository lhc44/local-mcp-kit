package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Keep existing entries intact. Reloading an intact sample reuses its
// entries, and a conflicting name gets a new, consistently wired copy.
func addDashboardSample(cfg *Config, exe string) string {
	sample := dashboardSample(exe)
	names := make(map[string]bool, len(cfg.Tools)+len(cfg.Flows))
	for _, tool := range cfg.Tools {
		names[tool.Name] = true
	}
	for _, flow := range cfg.Flows {
		names[flow.Name] = true
	}

	toolNames := make(map[string]string, len(sample.Tools))
	for _, tool := range sample.Tools {
		toolNames[tool.Name] = installExample(&cfg.Tools, names, tool.Name, tool,
			func(t Tool) string { return t.Name }, func(t *Tool, name string) { t.Name = name })
	}
	flow := sample.Flows[0]
	for i, step := range flow.Steps {
		flow.Steps[i].Tool = toolNames[step.Tool]
	}
	flowName := installExample(&cfg.Flows, names, flow.Name, flow,
		func(f Flow) string { return f.Name }, func(f *Flow, name string) { f.Name = name })

	contextNames := make(map[string]bool, len(cfg.Prompts))
	for _, prompt := range cfg.Prompts {
		contextNames[prompt.Name] = true
	}
	prompt := sample.Prompts[0]
	prompt.Template = strings.Replace(prompt.Template, flow.Name, flowName, 1)
	installExample(&cfg.Prompts, contextNames, prompt.Name, prompt,
		func(p Prompt) string { return p.Name }, func(p *Prompt, name string) { p.Name = name })

	contextNames = make(map[string]bool, len(cfg.Resources))
	for _, resource := range cfg.Resources {
		contextNames[resource.Name] = true
	}
	resource := sample.Resources[0]
	installExample(&cfg.Resources, contextNames, resource.Name, resource,
		func(r Resource) string { return r.Name }, func(r *Resource, name string) { r.Name = name })
	return flowName
}

func installExample[T any](entries *[]T, names map[string]bool, base string, example T,
	nameOf func(T) string, setName func(*T, string)) string {
	positions := make(map[string]int, len(*entries))
	for i, entry := range *entries {
		positions[nameOf(entry)] = i
	}
	for n := 0; ; n++ {
		name := base
		if n == 1 {
			name += "_demo"
		} else if n > 1 {
			name += fmt.Sprintf("_demo%d", n)
		}
		setName(&example, name)
		if !names[name] {
			*entries = append(*entries, example)
			names[name] = true
			return name
		}
		if i, ok := positions[name]; ok {
			// Marshal compacts the raw JSON in a saved workflow's bindings.
			current, _ := json.Marshal((*entries)[i])
			proposed, _ := json.Marshal(example)
			if bytes.Equal(current, proposed) {
				return name
			}
		}
	}
}

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"slices"
	"strings"
)

const maxContextEntries = 100
const maxContextText = 64 << 10
const maxAttachedResources = 8

type Prompt struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Template    string            `json:"template"`
	Tool        string            `json:"tool,omitempty"`
	Inputs      map[string]string `json:"inputs,omitempty"`
}

type Resource struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	MIMEType    string `json:"mimeType"`
	Text        string `json:"text"`
}

func (r Resource) uri() string {
	return "local-mcp-kit://resource/" + r.Name
}

func validateContexts(prompts []Prompt, resources []Resource) error {
	if len(prompts) > maxContextEntries || len(resources) > maxContextEntries {
		return fmt.Errorf("at most %d prompts and %d resources are supported", maxContextEntries, maxContextEntries)
	}
	promptNames := make(map[string]bool)
	for _, prompt := range prompts {
		if !namePattern.MatchString(prompt.Name) {
			return fmt.Errorf("invalid prompt name %q", prompt.Name)
		}
		if err := validateEntry(prompt.Name, prompt.Description, nil, promptNames); err != nil {
			return fmt.Errorf("prompt: %w", err)
		}
		if strings.TrimSpace(prompt.Template) == "" || len(prompt.Template) > maxContextText {
			return fmt.Errorf("prompt %s: template must contain 1–%d bytes", prompt.Name, maxContextText)
		}
		for _, slot := range slotPattern.FindAllStringSubmatch(prompt.Template, -1) {
			if _, exists := prompt.Inputs[slot[1]]; !exists {
				return fmt.Errorf("prompt %s: undeclared parameter %q", prompt.Name, slot[1])
			}
		}
		if len(prompt.Inputs) > 32 {
			return fmt.Errorf("prompt %s: at most 32 parameters are supported", prompt.Name)
		}
		for name, description := range prompt.Inputs {
			if !namePattern.MatchString(name) || len(description) > 4096 {
				return fmt.Errorf("prompt %s: invalid parameter %q", prompt.Name, name)
			}
		}
	}
	resourceNames := make(map[string]bool)
	for _, resource := range resources {
		if !namePattern.MatchString(resource.Name) {
			return fmt.Errorf("invalid resource name %q", resource.Name)
		}
		if err := validateEntry(resource.Name, resource.Description, nil, resourceNames); err != nil {
			return fmt.Errorf("resource: %w", err)
		}
		if len(resource.Text) > maxContextText {
			return fmt.Errorf("resource %s: text exceeds %d bytes", resource.Name, maxContextText)
		}
		mediaType, params, err := mime.ParseMediaType(resource.MIMEType)
		if err != nil || (mediaType != "application/json" && !strings.HasPrefix(mediaType, "text/")) ||
			(params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
			return fmt.Errorf("resource %s: MIME type must describe UTF-8 text or application/json", resource.Name)
		}
		if mediaType == "application/json" && !json.Valid([]byte(resource.Text)) {
			return fmt.Errorf("resource %s: content is not valid JSON", resource.Name)
		}
	}
	return nil
}

func (cfg Config) validateContextLinks() error {
	if err := validateContexts(cfg.Prompts, cfg.Resources); err != nil {
		return err
	}
	known := make(map[string]bool, len(cfg.Resources))
	for _, resource := range cfg.Resources {
		known[resource.Name] = true
	}
	entries := make(map[string][]string, len(cfg.Tools)+len(cfg.Flows))
	for _, tool := range cfg.Tools {
		entries[tool.Name] = tool.Resources
	}
	for _, flow := range cfg.Flows {
		entries[flow.Name] = flow.Resources
	}
	for name, names := range entries {
		if len(names) > maxAttachedResources {
			return fmt.Errorf("%s: at most %d attached resources are supported", name, maxAttachedResources)
		}
		seen := make(map[string]bool)
		for _, resource := range names {
			if !known[resource] || seen[resource] {
				return fmt.Errorf("%s: unknown or duplicate attached resource %q", name, resource)
			}
			seen[resource] = true
		}
	}
	for _, prompt := range cfg.Prompts {
		if _, ok := entries[prompt.Tool]; prompt.Tool != "" && !ok {
			return fmt.Errorf("prompt %s references unknown tool or workflow %q", prompt.Name, prompt.Tool)
		}
	}
	return nil
}

func (cfg Config) attachedResources(name string) []string {
	for _, tool := range cfg.Tools {
		if tool.Name == name {
			return tool.Resources
		}
	}
	for _, flow := range cfg.Flows {
		if flow.Name == name {
			return flow.Resources
		}
	}
	return nil
}

type promptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required"`
}

func listPrompts(cfg Config) []map[string]any {
	items := make([]map[string]any, 0, len(cfg.Prompts))
	prompts := slices.Clone(cfg.Prompts)
	slices.SortFunc(prompts, func(a, b Prompt) int { return cmp.Compare(a.Name, b.Name) })
	for _, prompt := range prompts {
		args := make([]promptArgument, 0, len(prompt.Inputs))
		for name, description := range prompt.Inputs {
			args = append(args, promptArgument{Name: name, Description: description, Required: true})
		}
		slices.SortFunc(args, func(a, b promptArgument) int { return cmp.Compare(a.Name, b.Name) })
		items = append(items, map[string]any{"name": prompt.Name, "description": prompt.Description, "arguments": args})
	}
	return items
}

func listResources(cfg Config) []map[string]string {
	items := make([]map[string]string, 0, len(cfg.Resources))
	resources := slices.Clone(cfg.Resources)
	slices.SortFunc(resources, func(a, b Resource) int { return cmp.Compare(a.Name, b.Name) })
	for _, r := range resources {
		items = append(items, map[string]string{"uri": r.uri(), "name": r.Name, "description": r.Description, "mimeType": r.MIMEType})
	}
	return items
}

func promptResult(cfg Config, params map[string]json.RawMessage) (map[string]any, error) {
	var name string
	if err := json.Unmarshal(params["name"], &name); err != nil {
		return nil, errors.New("Missing prompt name")
	}
	index := slices.IndexFunc(cfg.Prompts, func(p Prompt) bool { return p.Name == name })
	if index < 0 {
		return nil, errors.New("Unknown prompt")
	}
	var arguments map[string]json.RawMessage
	if raw := params["arguments"]; len(raw) > 0 && (raw[0] != '{' || json.Unmarshal(raw, &arguments) != nil) {
		return nil, errors.New("arguments must be an object")
	}
	prompt := cfg.Prompts[index]
	inputs := make(map[string]Parameter, len(prompt.Inputs))
	for input := range prompt.Inputs {
		inputs[input] = Parameter{Type: "string"}
	}
	values, err := validateArguments(arguments, inputs)
	if err != nil {
		return nil, err
	}
	var text strings.Builder
	previous := 0
	for _, match := range slotPattern.FindAllStringSubmatchIndex(prompt.Template, -1) {
		value := values[prompt.Template[match[2]:match[3]]].text
		if text.Len()+match[0]-previous+len(value) > maxContextText {
			return nil, errors.New("Rendered prompt exceeds 64 KiB")
		}
		text.WriteString(prompt.Template[previous:match[0]])
		text.WriteString(value)
		previous = match[1]
	}
	if text.Len()+len(prompt.Template)-previous > maxContextText {
		return nil, errors.New("Rendered prompt exceeds 64 KiB")
	}
	text.WriteString(prompt.Template[previous:])
	if prompt.Tool != "" {
		fmt.Fprintf(&text, "\n\nMCP 工具 / MCP tool: %s", prompt.Tool)
	}
	messages := []map[string]any{{
		"role": "user", "content": map[string]string{"type": "text", "text": text.String()},
	}}
	for _, name := range cfg.attachedResources(prompt.Tool) {
		for _, resource := range cfg.Resources {
			if resource.Name == name {
				messages = append(messages, map[string]any{"role": "user", "content": map[string]any{
					"type": "resource", "resource": resource.content(),
				}})
				break
			}
		}
	}
	return map[string]any{"description": prompt.Description, "messages": messages}, nil
}

func (r Resource) content() map[string]string {
	return map[string]string{"uri": r.uri(), "mimeType": r.MIMEType, "text": r.Text}
}

func resourceResult(cfg Config, params map[string]json.RawMessage) (map[string]any, *rpcError) {
	var uri string
	if err := json.Unmarshal(params["uri"], &uri); err != nil || uri == "" {
		return nil, &rpcError{Code: -32602, Message: "Missing resource URI"}
	}
	for _, r := range cfg.Resources {
		if r.uri() == uri {
			return map[string]any{"contents": []map[string]string{r.content()}}, nil
		}
	}
	return nil, &rpcError{Code: -32602, Message: "Resource not found", Data: map[string]string{"uri": uri}}
}

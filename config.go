package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	configVersion = 1
	maxFile       = 2 << 20
	maxTools      = 100
	maxSteps      = 32
	maxVariables  = 32
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var slotPattern = regexp.MustCompile(`\{\{input\.([a-z][a-z0-9_-]{0,63})\}\}`)

type Parameter struct {
	Type        string          `json:"type"`
	Description string          `json:"description,omitempty"`
	Optional    bool            `json:"optional,omitempty"`
	Default     json.RawMessage `json:"default,omitempty"`
}

type EntryOptions struct {
	Title       string   `json:"title,omitempty"`
	SaveDetails bool     `json:"saveDetails,omitempty"`
	Group       string   `json:"group,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	LocalOnly   bool     `json:"localOnly,omitempty"`
}

func (entry EntryOptions) validate() error {
	if utf8.RuneCountInString(entry.Title) > 80 || strings.ContainsAny(entry.Title, "\r\n\x00") {
		return errors.New("display title must be a single line of at most 80 characters")
	}
	if len(entry.Group) > 128 || len(entry.Tags) > 12 {
		return errors.New("a group is limited to 128 bytes and an entry to 12 tags")
	}
	seen := make(map[string]bool)
	for _, tag := range entry.Tags {
		if strings.TrimSpace(tag) == "" || len(tag) > 64 || seen[tag] {
			return fmt.Errorf("invalid or duplicate tag %q", tag)
		}
		seen[tag] = true
	}
	return nil
}

type Tool struct {
	EntryOptions
	Name           string               `json:"name"`
	Description    string               `json:"description"`
	Inputs         map[string]Parameter `json:"inputs,omitempty"`
	Kind           string               `json:"kind"`
	Target         string               `json:"target,omitempty"`
	Connection     string               `json:"connection,omitempty"`
	SQL            string               `json:"sql,omitempty"`
	Bind           []string             `json:"bind,omitempty"`
	MaxRows        *int                 `json:"maxRows,omitempty"`
	MaxResultBytes *int                 `json:"maxResultBytes,omitempty"`
	Shell          string               `json:"shell,omitempty"`
	Command        string               `json:"command,omitempty"`
	Runtime        string               `json:"runtime,omitempty"`
	Args           []string             `json:"args,omitempty"`
	Stdin          string               `json:"stdin,omitempty"`
	Cwd            string               `json:"cwd,omitempty"`
	Timeout        int                  `json:"timeoutSeconds,omitempty"`
	Encoding       string               `json:"encoding,omitempty"`
	Resources      []string             `json:"resources,omitempty"`
	AIColumns      []queryColumn        `json:"aiColumns,omitempty"`
}

type Flow struct {
	EntryOptions
	Example     map[string]json.RawMessage `json:"example,omitempty"`
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Inputs      map[string]Parameter       `json:"inputs,omitempty"`
	Variables   map[string]Parameter       `json:"variables,omitempty"`
	Steps       []Step                     `json:"steps"`
	Output      []FlowOutputField          `json:"output,omitempty"`
	Timeout     int                        `json:"timeoutSeconds,omitempty"`
	Resources   []string                   `json:"resources,omitempty"`
}

type FlowOutputField struct {
	Name  string          `json:"name"`
	From  json.RawMessage `json:"from,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
}

type Step struct {
	ID        string                     `json:"id"`
	Position  *StepPosition              `json:"position,omitempty"`
	Loop      *Loop                      `json:"loop,omitempty"`
	Tool      string                     `json:"tool,omitempty"`
	Condition *Condition                 `json:"condition,omitempty"`
	Assign    *Assignment                `json:"assign,omitempty"`
	When      *Gate                      `json:"when,omitempty"`
	With      map[string]json.RawMessage `json:"with,omitempty"`
}

type StepPosition struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// An object in a step's with map is a reference; scalar values are literals.
type Reference struct {
	Input    string  `json:"input,omitempty"`
	Variable string  `json:"variable,omitempty"`
	Step     string  `json:"step,omitempty"`
	Output   string  `json:"output,omitempty"`
	Field    *string `json:"field,omitempty"`
	Pointer  *string `json:"pointer,omitempty"`
}

type Config struct {
	Version         int                   `json:"version"`
	Tools           []Tool                `json:"tools"`
	Flows           []Flow                `json:"flows"`
	Prompts         []Prompt              `json:"prompts,omitempty"`
	Resources       []Resource            `json:"resources,omitempty"`
	MySQL           []MySQLConnection     `json:"mysql,omitempty"`
	AIDrafts        map[string]queryDraft `json:"aiDrafts,omitempty"`
	AIQueryVersions []queryVersion        `json:"aiQueryVersions,omitempty"`
}

func emptyConfig() Config {
	return Config{Version: configVersion, Tools: []Tool{}, Flows: []Flow{}}
}

func readFileJSON(path string, dest any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxFile+1))
	if err != nil {
		return err
	}
	if len(content) > maxFile {
		return fmt.Errorf("%s exceeds %d bytes", path, maxFile)
	}
	content = bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf})
	if content = bytes.TrimSpace(content); len(content) == 0 || content[0] != '{' {
		return fmt.Errorf("%s: expected a JSON object", path)
	}
	if err := strictJSON(content, dest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func strictJSON(data []byte, dest any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func loadConfig(path string, allowMissing bool) (Config, error) {
	cfg := emptyConfig()
	err := readFileJSON(path, &cfg)
	if errors.Is(err, os.ErrNotExist) && allowMissing {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	return cfg, cfg.validate()
}

func saveConfig(path string, cfg Config) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > maxFile {
		return fmt.Errorf("configuration exceeds %d bytes", maxFile)
	}
	return atomicWrite(path, append(data, '\n'))
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".local-mcp-kit-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	if err := errors.Join(writeErr, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func (cfg Config) validate() error {
	if cfg.Version != configVersion {
		return fmt.Errorf("unsupported config version %d", cfg.Version)
	}
	if len(cfg.Tools)+len(cfg.Flows) > maxTools {
		return fmt.Errorf("at most %d tools and workflows are supported", maxTools)
	}
	if cfg.Tools == nil || cfg.Flows == nil {
		return errors.New("tools and flows must be arrays")
	}
	connections := make(map[string]bool)
	if len(cfg.MySQL) > maxTools {
		return errors.New("too many MySQL connections")
	}
	for _, connection := range cfg.MySQL {
		if err := connection.validate(); err != nil {
			return fmt.Errorf("MySQL connection %q: %w", connection.Name, err)
		}
		if connections[connection.Name] {
			return fmt.Errorf("duplicate MySQL connection %q", connection.Name)
		}
		connections[connection.Name] = true
	}
	names := make(map[string]bool)
	tools := make(map[string]Tool)
	for _, tool := range cfg.Tools {
		if err := validateEntry(tool.Name, tool.Description, tool.Inputs, names); err != nil {
			return err
		}
		if err := tool.validate(); err != nil {
			return fmt.Errorf("tool %s: %w", tool.Name, err)
		}
		if tool.Kind == "mysql" && !connections[tool.Connection] {
			return fmt.Errorf("tool %s references unknown MySQL connection %q", tool.Name, tool.Connection)
		}
		tools[tool.Name] = tool
	}
	for _, flow := range cfg.Flows {
		if err := validateEntry(flow.Name, flow.Description, flow.Inputs, names); err != nil {
			return err
		}
		if err := flow.validate(tools); err != nil {
			return fmt.Errorf("workflow %s: %w", flow.Name, err)
		}
	}
	if len(cfg.AIDrafts) > maxQueryDrafts || len(cfg.AIQueryVersions) > maxQueryVersions {
		return errors.New("AI 查询草稿或版本记录数量超过上限")
	}
	if cfg.aiQueriesEnabled() {
		for name := range aiMCPTools {
			if names[name] {
				return fmt.Errorf("AI 查询入口 %q 与已有工具或工作流同名，请先调整名称", name)
			}
		}
	}
	return cfg.validateContextLinks()
}

func validateEntry(name, description string, inputs map[string]Parameter, seen map[string]bool) error {
	if !toolNamePattern.MatchString(name) || seen[name] {
		return fmt.Errorf("invalid or duplicate name %q (use 1–128 ASCII letters, digits, _, - or .)", name)
	}
	if strings.TrimSpace(description) == "" || len(description) > 4096 {
		return fmt.Errorf("%s: description must contain 1–4096 bytes", name)
	}
	seen[name] = true
	for key, p := range inputs {
		if !namePattern.MatchString(key) || !slices.Contains([]string{"string", "integer", "number", "boolean"}, p.Type) {
			return fmt.Errorf("%s: invalid parameter %q or unsupported type %q", name, key, p.Type)
		}
		if len(p.Default) != 0 {
			if !p.Optional {
				return fmt.Errorf("%s: default value requires optional parameter %q", name, key)
			}
			if _, err := parameterText(p.Default, p.Type); err != nil {
				return fmt.Errorf("%s: default value for parameter %q: %w", name, key, err)
			}
		}
	}
	return nil
}

func (tool Tool) validate() error {
	if err := tool.EntryOptions.validate(); err != nil {
		return err
	}
	if err := tool.validateShell(); err != nil {
		return err
	}
	if tool.Kind == "mysql" {
		return tool.validateMySQL(tool.AIColumns != nil)
	}
	if tool.AIColumns != nil || tool.Connection != "" || tool.SQL != "" || len(tool.Bind) != 0 || tool.MaxRows != nil || tool.MaxResultBytes != nil {
		return errors.New("SQL settings require a MySQL tool")
	}
	switch tool.Kind {
	case "cli":
		if tool.Runtime != "" {
			return errors.New("runtime is only for python and jar")
		}
	case "python":
		if !strings.EqualFold(filepath.Ext(tool.Target), ".py") {
			return errors.New("python target must be a .py file")
		}
	case "jar":
		if !strings.EqualFold(filepath.Ext(tool.Target), ".jar") {
			return errors.New("jar target must be an executable .jar")
		}
	default:
		return fmt.Errorf("unknown kind %q", tool.Kind)
	}
	if (tool.Shell == "" && strings.TrimSpace(tool.Target) == "") || strings.Contains(tool.Target, "{{") ||
		strings.Contains(tool.Runtime, "{{") || strings.Contains(tool.Cwd, "{{") {
		return errors.New("target is required; target, runtime and cwd are fixed")
	}
	if err := validateTimeout(tool.Timeout); err != nil {
		return err
	}
	if !validOutputEncoding(tool.Encoding) {
		return fmt.Errorf("unsupported output encoding %q", tool.Encoding)
	}
	for _, template := range append(slices.Clone(tool.Args), tool.Stdin) {
		if strings.Contains(slotPattern.ReplaceAllString(template, ""), "{{") {
			return fmt.Errorf("invalid placeholder in %q", template)
		}
		for _, match := range slotPattern.FindAllStringSubmatch(template, -1) {
			if _, ok := tool.Inputs[match[1]]; !ok {
				return fmt.Errorf("undeclared parameter %q", match[1])
			}
		}
	}
	return nil
}

func validateTimeout(seconds int) error {
	if seconds < 0 || seconds > 600 {
		return errors.New("timeoutSeconds must be between 1 and 600, or 0 for the default")
	}
	return nil
}

type bindingScope struct {
	inputs, variables map[string]Parameter
	steps             map[string]bool
}

func (flow Flow) validate(tools map[string]Tool) error {
	if err := flow.EntryOptions.validate(); err != nil {
		return err
	}
	if flow.Example != nil {
		if _, err := validateArguments(flow.Example, flow.Inputs); err != nil {
			return fmt.Errorf("workflow example: %w", err)
		}
	}
	if err := validateTimeout(flow.Timeout); err != nil {
		return err
	}
	if len(flow.Steps) == 0 || len(flow.Steps) > maxSteps {
		return fmt.Errorf("expected 1–%d steps", maxSteps)
	}
	if len(flow.Variables) > maxVariables {
		return fmt.Errorf("at most %d workflow variables are supported", maxVariables)
	}
	for name, variable := range flow.Variables {
		if !namePattern.MatchString(name) || !slices.Contains([]string{"string", "integer", "number", "boolean"}, variable.Type) || variable.Optional || len(variable.Default) != 0 {
			return fmt.Errorf("invalid workflow variable %q or type %q", name, variable.Type)
		}
	}
	scope := bindingScope{inputs: flow.Inputs, variables: flow.Variables, steps: make(map[string]bool)}
	conditions := make(map[string]bool)
	for _, step := range flow.Steps {
		if !namePattern.MatchString(step.ID) || scope.steps[step.ID] {
			return fmt.Errorf("invalid or duplicate step ID %q", step.ID)
		}
		if p := step.Position; p != nil && (p.X < 0 || p.X > 10000 || p.Y < 0 || p.Y > 10000) {
			return fmt.Errorf("step %s: canvas position must be between 0 and 10000", step.ID)
		}
		if step.When != nil && !conditions[step.When.Step] {
			return fmt.Errorf("step %s: gate must point to a previous unguarded condition", step.ID)
		}
		if step.Condition != nil {
			if step.Tool != "" || len(step.With) != 0 || step.When != nil || step.Loop != nil || step.Assign != nil {
				return fmt.Errorf("step %s: a condition step cannot also launch a tool or have a gate", step.ID)
			}
			if err := step.Condition.validate(scope); err != nil {
				return fmt.Errorf("step %s: %w", step.ID, err)
			}
			scope.steps[step.ID], conditions[step.ID] = true, true
			continue
		}
		if step.Assign != nil {
			if step.Tool != "" || len(step.With) != 0 || step.Loop != nil {
				return fmt.Errorf("step %s: group assignment and tool calls in separate blocks", step.ID)
			}
			if err := step.Assign.validate(scope); err != nil {
				return fmt.Errorf("step %s: %w", step.ID, err)
			}
			scope.steps[step.ID] = true
			continue
		}
		tool, ok := tools[step.Tool]
		if !ok {
			return fmt.Errorf("step %s: unknown registered tool %q", step.ID, step.Tool)
		}
		if step.Loop != nil {
			if err := step.Loop.validate(tool, step.With, scope); err != nil {
				return fmt.Errorf("step %s loop: %w", step.ID, err)
			}
		}
		for key, parameter := range tool.Inputs {
			if parameter.Optional || (step.Loop != nil && step.Loop.Input == key) {
				continue
			}
			if _, ok := step.With[key]; !ok {
				return fmt.Errorf("step %s: missing mapping for %q", step.ID, key)
			}
		}
		for key, raw := range step.With {
			param, ok := tool.Inputs[key]
			if !ok {
				return fmt.Errorf("step %s: unknown tool input %q", step.ID, key)
			}
			if err := scope.validate(raw, param.Type); err != nil {
				return fmt.Errorf("step %s input %s: %w", step.ID, key, err)
			}
		}
		scope.steps[step.ID] = true
	}
	seenFields := make(map[string]bool, len(flow.Output))
	for _, field := range flow.Output {
		if strings.TrimSpace(field.Name) == "" || seenFields[field.Name] {
			return fmt.Errorf("invalid or duplicate workflow output field %q", field.Name)
		}
		seenFields[field.Name] = true
		if len(field.From) != 0 && len(field.Value) == 0 {
			if err := scope.validate(field.From, ""); err != nil {
				return fmt.Errorf("workflow output field %q: %w", field.Name, err)
			}
		} else if len(field.From) != 0 || !json.Valid(field.Value) {
			return fmt.Errorf("workflow output field %q requires a source or a fixed JSON value", field.Name)
		}
	}
	return nil
}

func (scope bindingScope) validate(raw json.RawMessage, want string) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		if want == "" {
			return errors.New("expected an output reference")
		}
		_, err := parameterText(raw, want)
		return err
	}
	var ref Reference
	if err := strictJSON(raw, &ref); err != nil {
		return err
	}
	if ref.Input != "" || ref.Variable != "" {
		name, available, kind := ref.Input, scope.inputs, "workflow input"
		if ref.Variable != "" {
			name, available, kind = ref.Variable, scope.variables, "workflow variable"
		}
		item, ok := available[name]
		if !ok || (ref.Variable != "" && ref.Input != "") || ref.Step != "" || ref.Output != "" || ref.Field != nil || ref.Pointer != nil {
			return fmt.Errorf("invalid %s reference %q", kind, name)
		}
		if want != "" && item.Type != want && !(item.Type == "integer" && want == "number") {
			return fmt.Errorf("%s %q is %s, expected %s", kind, name, item.Type, want)
		}
		return nil
	}
	if !scope.steps[ref.Step] {
		return fmt.Errorf("reference must point to a previous step: %q", ref.Step)
	}
	switch ref.Output {
	case "stdout", "stderr":
		if (want == "" || want == "string") && ref.Field == nil && ref.Pointer == nil {
			return nil
		}
	case "json":
		if ref.Pointer == nil || (ref.Field == nil && (*ref.Pointer == "" || strings.HasPrefix(*ref.Pointer, "/"))) {
			return nil
		}
	}
	if want == "" {
		return fmt.Errorf("invalid output reference %q", ref.Output)
	}
	return fmt.Errorf("invalid output binding %q for %s", ref.Output, want)
}

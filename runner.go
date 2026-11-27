package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const maxOutput = 64 << 10

type Result struct {
	Stdout          string   `json:"stdout"`
	Stderr          string   `json:"stderr"`
	ExitCode        int      `json:"exitCode"`
	Truncated       bool     `json:"truncated,omitempty"`
	Error           string   `json:"error,omitempty"`
	Steps           []string `json:"completedSteps,omitempty"`
	Failed          string   `json:"failedStep,omitempty"`
	stdoutTruncated bool
	stderrTruncated bool
}

func failure(err error) Result {
	return Result{ExitCode: -1, Error: err.Error()}
}

type limitedOutput struct {
	data      bytes.Buffer
	truncated bool
}

func (out *limitedOutput) Write(p []byte) (int, error) {
	count := len(p)
	remaining := maxOutput - out.data.Len()
	if len(p) > remaining {
		out.truncated = true
		p = p[:remaining]
	}
	_, _ = out.data.Write(p)
	return count, nil
}

func (out *limitedOutput) text(encoding string) string {
	data := out.data.Bytes()
	switch encoding {
	case "gbk":
		data, _ = simplifiedchinese.GBK.NewDecoder().Bytes(data)
	case "gb18030":
		data, _ = simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	}
	return strings.ToValidUTF8(string(data), "\uFFFD")
}

func parameterText(raw json.RawMessage, kind string) (string, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	switch v := value.(type) {
	case string:
		if kind == "string" && !strings.ContainsRune(v, 0) {
			return v, nil
		}
	case bool:
		if kind == "boolean" {
			return strconv.FormatBool(v), nil
		}
	case json.Number:
		if kind == "number" {
			if _, err := v.Float64(); err == nil {
				return v.String(), nil
			}
		}
		if kind == "integer" {
			if n, ok := integerValue(v); ok {
				return strconv.FormatInt(n, 10), nil
			}
		}
	}
	return "", fmt.Errorf("expected %s (strings cannot contain NUL; integers must fit int64)", kind)
}

func integerValue(v json.Number) (int64, bool) {
	if n, err := v.Int64(); err == nil {
		return n, true
	}
	literal := strings.ToLower(v.String())
	if len(literal) > 128 {
		return 0, false
	}
	if _, exp, hasExp := strings.Cut(literal, "e"); hasExp {
		e, err := strconv.Atoi(exp)
		if err != nil || e < -1000 || e > 1000 {
			return 0, false
		}
	}
	rat, ok := new(big.Rat).SetString(literal)
	if !ok || !rat.IsInt() || !rat.Num().IsInt64() {
		return 0, false
	}
	return rat.Num().Int64(), true
}

func validateArguments(args map[string]json.RawMessage, inputs map[string]Parameter) (map[string]string, error) {
	for name := range args {
		if _, ok := inputs[name]; !ok {
			return nil, fmt.Errorf("unexpected argument %q", name)
		}
	}
	values := make(map[string]string, len(inputs))
	for name, input := range inputs {
		raw, ok := args[name]
		if !ok {
			return nil, fmt.Errorf("missing required argument %q", name)
		}
		value, err := parameterText(raw, input.Type)
		if err != nil {
			return nil, fmt.Errorf("argument %q: %w", name, err)
		}
		values[name] = value
	}
	return values, nil
}

func resolvePath(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

func executableReference(base, name string) string {
	if filepath.IsAbs(name) || strings.ContainsAny(name, "/\\") {
		return resolvePath(base, name)
	}
	return name
}

func (tool Tool) launcher(base string) (string, []string, error) {
	command := tool.Target
	var prefix []string
	if tool.Kind != "cli" {
		target := resolvePath(base, tool.Target)
		if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
			return "", nil, fmt.Errorf("target file is unavailable: %s", target)
		}
		command = tool.Runtime
		switch tool.Kind {
		case "python":
			if command == "" {
				command = "python"
			}
			prefix = []string{target}
		case "jar":
			if command == "" {
				command = "java"
			}
			prefix = []string{"-Dfile.encoding=UTF-8", "-jar", javaArchivePath(target)}
		}
	}
	executable, err := exec.LookPath(executableReference(base, command))
	if err != nil {
		return "", nil, fmt.Errorf("find executable %q: %w", command, err)
	}
	if runtime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(executable)) {
		case ".exe", ".com":
		default:
			return "", nil, fmt.Errorf("expected an .exe or .com executable: %s", executable)
		}
	}
	return executable, prefix, nil
}

func duration(seconds, fallback int) time.Duration {
	if seconds == 0 {
		seconds = fallback
	}
	return time.Duration(seconds) * time.Second
}

func (tool Tool) run(ctx context.Context, base string, args map[string]json.RawMessage) Result {
	values, err := validateArguments(args, tool.Inputs)
	if err != nil {
		return failure(err)
	}
	executable, argv, err := tool.launcher(base)
	if err != nil {
		return failure(err)
	}
	render := func(s string) string {
		return slotPattern.ReplaceAllStringFunc(s, func(slot string) string {
			return values[slot[8:len(slot)-2]]
		})
	}
	for _, template := range tool.Args {
		argv = append(argv, render(template))
	}
	ctx, cancel := context.WithTimeout(ctx, duration(tool.Timeout, 30))
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, argv...)
	configureProcess(cmd)
	cmd.Dir = resolvePath(base, tool.Cwd)
	cmd.WaitDelay = time.Second
	if tool.Kind == "python" {
		cmd.Env = append(cmd.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	}
	var stdout, stderr limitedOutput
	cmd.Stdin = strings.NewReader(render(tool.Stdin))
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	result := Result{
		Stdout: stdout.text(tool.Encoding), Stderr: stderr.text(tool.Encoding),
		ExitCode: -1, Truncated: stdout.truncated || stderr.truncated,
		stdoutTruncated: stdout.truncated, stderrTruncated: stderr.truncated,
	}
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	switch {
	case err == nil:
	case ctx.Err() != nil:
		result.Error = ctx.Err().Error()
	default:
		result.Error = err.Error()
	}
	return result
}

func (flow Flow) run(ctx context.Context, base string, tools map[string]Tool, args map[string]json.RawMessage) Result {
	if _, err := validateArguments(args, flow.Inputs); err != nil {
		return failure(err)
	}
	ctx, cancel := context.WithTimeout(ctx, duration(flow.Timeout, 120))
	defer cancel()
	outputs := make(map[string]Result)
	completed := make([]string, 0, len(flow.Steps))
	var result Result
	for _, step := range flow.Steps {
		bound := make(map[string]json.RawMessage)
		for name, raw := range step.With {
			value, err := bindArgument(raw, args, outputs)
			if err != nil {
				result = failure(fmt.Errorf("bind %s: %w", name, err))
				result.Failed, result.Steps = step.ID, completed
				return result
			}
			bound[name] = value
		}
		result = tools[step.Tool].run(ctx, base, bound)
		if result.Error != "" {
			result.Failed, result.Steps = step.ID, completed
			return result
		}
		outputs[step.ID] = result
		completed = append(completed, step.ID)
	}
	result.Steps = completed
	return result
}

func bindArgument(raw json.RawMessage, inputs map[string]json.RawMessage, outputs map[string]Result) (json.RawMessage, error) {
	if raw[0] != '{' {
		return raw, nil
	}
	var ref Reference
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, err
	}
	if ref.Input != "" {
		return inputs[ref.Input], nil
	}
	result := outputs[ref.Step]
	if ref.Output == "stderr" {
		if result.stderrTruncated {
			return nil, fmt.Errorf("step %s stderr exceeded %d bytes", ref.Step, maxOutput)
		}
		return json.Marshal(result.Stderr)
	}
	if result.stdoutTruncated {
		return nil, fmt.Errorf("step %s stdout exceeded %d bytes", ref.Step, maxOutput)
	}
	if ref.Output == "stdout" {
		return json.Marshal(result.Stdout)
	}
	data := json.RawMessage(strings.TrimPrefix(strings.TrimSpace(result.Stdout), "\uFEFF"))
	if !json.Valid(data) {
		return nil, fmt.Errorf("step %s did not emit a single JSON value", ref.Step)
	}
	if ref.Field == nil {
		return data, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("step %s stdout must be a JSON object", ref.Step)
	}
	value, ok := object[*ref.Field]
	if !ok {
		return nil, fmt.Errorf("step %s JSON field %q is missing", ref.Step, *ref.Field)
	}
	return value, nil
}

type Catalog struct {
	config    Config
	base      string
	statsPath string
	tools     map[string]Tool
	flows     map[string]Flow
}

func newCatalog(config Config, path string) Catalog {
	catalog := Catalog{config: config, base: filepath.Dir(path), statsPath: path + ".stats.json", tools: make(map[string]Tool), flows: make(map[string]Flow)}
	for _, tool := range config.Tools {
		catalog.tools[tool.Name] = tool
	}
	for _, flow := range config.Flows {
		catalog.flows[flow.Name] = flow
	}
	return catalog
}

func (c Catalog) call(ctx context.Context, name string, args map[string]json.RawMessage) Result {
	started := time.Now()
	var result Result
	if tool, ok := c.tools[name]; ok {
		result = tool.run(ctx, c.base, args)
	} else if flow, ok := c.flows[name]; ok {
		result = flow.run(ctx, c.base, c.tools, args)
	} else {
		return failure(fmt.Errorf("unknown tool %q", name))
	}
	// Dashboard, CLI, and MCP can be separate processes. Statistics share a
	// locked file and never hold the lock while running the user's program.
	if err := recordStats(c.statsPath, name, time.Since(started), result.Error == ""); err != nil {
		fmt.Fprintf(os.Stderr, "Local MCP Kit: cannot record call statistics: %v\n", err)
	}
	return result
}

func (c Catalog) contains(name string) bool {
	_, tool := c.tools[name]
	_, flow := c.flows[name]
	return tool || flow
}

func writeJSON(w io.Writer, data any, pretty bool) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if pretty {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(data)
}

var errReported = errors.New("error already displayed")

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
	Skipped         []string `json:"skippedSteps,omitempty"`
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
	return tool.launcherWithFiles(base, func(string) bool { return false })
}

func (tool Tool) launcherWithFiles(base string, bundled func(string) bool) (string, []string, error) {
	command := tool.Target
	if tool.Kind == "cli" && command == kitExecutable {
		exe, err := os.Executable()
		return exe, nil, err
	}
	var prefix []string
	if tool.Kind != "cli" {
		target := resolvePath(base, tool.Target)
		if !bundled(target) {
			if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
				return "", nil, fmt.Errorf("target file is unavailable: %s", target)
			}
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
	executable := executableReference(base, command)
	if !bundled(executable) {
		found, err := exec.LookPath(executable)
		if err != nil {
			return "", nil, fmt.Errorf("find executable %q: %w", command, err)
		}
		executable = found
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

func (flow Flow) run(ctx context.Context, catalog Catalog, args map[string]json.RawMessage, observe func(StepTrace)) Result {
	if _, err := validateArguments(args, flow.Inputs); err != nil {
		return failure(err)
	}
	ctx, cancel := context.WithTimeout(ctx, duration(flow.Timeout, 120))
	defer cancel()
	values := flowValues{inputs: args, variables: make(map[string]json.RawMessage, len(flow.Variables)), outputs: make(map[string]Result)}
	for name, variable := range flow.Variables {
		values.variables[name] = defaultVariable(variable.Type)
	}
	completed := make([]string, 0, len(flow.Steps))
	passed := make(map[string]bool)
	var skipped []string
	var result Result
	for _, step := range flow.Steps {
		if step.When != nil && passed[step.When.Step] != step.When.Pass {
			skipped = append(skipped, step.ID)
			if observe != nil {
				trace := traceForStep(step)
				trace.Status = "skipped"
				trace.Reason = fmt.Sprintf("%s = %t", step.When.Step, passed[step.When.Step])
				observe(trace)
			}
			continue
		}
		var trace *StepTrace
		started := time.Now()
		if observe != nil {
			item := traceForStep(step)
			trace = &item
		}
		switch {
		case ctx.Err() != nil:
			result = failure(ctx.Err())
		case step.Condition != nil:
			result, passed[step.ID] = step.Condition.run(values, trace)
		case step.Assign != nil:
			if trace != nil {
				trace.Variable, trace.Before = step.Assign.Variable, clipTrace(string(values.variables[step.Assign.Variable]))
			}
			result = step.Assign.run(values, flow.Variables[step.Assign.Variable].Type)
			if trace != nil && result.Error == "" {
				trace.Input, trace.After = clipTrace(result.Stdout), clipTrace(result.Stdout)
			}
		default:
			result = runFlowTool(ctx, catalog, step, values, trace)
		}
		if trace != nil {
			trace.Status = "success"
			trace.ElapsedMS = time.Since(started).Milliseconds()
			trace.Output, trace.ErrorOutput = clipTrace(result.Stdout), clipTrace(result.Stderr)
			if result.Error != "" {
				trace.Status, trace.Reason = "failed", clipTrace(result.Error)
			}
			observe(*trace)
		}
		if result.Error != "" {
			result.Failed, result.Steps, result.Skipped = step.ID, completed, skipped
			return result
		}
		values.outputs[step.ID] = result
		completed = append(completed, step.ID)
	}
	result.Steps, result.Skipped = completed, skipped
	return result
}

func traceForStep(step Step) StepTrace {
	kind := "tool"
	switch {
	case step.Condition != nil:
		kind = "condition"
	case step.Assign != nil:
		kind = "assignment"
	case step.Loop != nil:
		kind = "loop"
	}
	return StepTrace{ID: step.ID, Kind: kind, Tool: step.Tool}
}

func runFlowTool(ctx context.Context, catalog Catalog, step Step, values flowValues, trace *StepTrace) Result {
	bound := make(map[string]json.RawMessage)
	for name, raw := range step.With {
		value, err := values.resolve(raw)
		if err != nil {
			return failure(fmt.Errorf("bind %s: %w", name, err))
		}
		bound[name] = value
	}
	if trace != nil {
		trace.Input = traceJSON(bound)
	}
	tool := catalog.tools[step.Tool]
	if step.Loop != nil {
		return step.Loop.run(ctx, catalog, tool, values, bound, trace)
	}
	return catalog.runTool(ctx, tool, bound)
}

type flowValues struct {
	inputs, variables map[string]json.RawMessage
	outputs           map[string]Result
}

func (values flowValues) resolve(raw json.RawMessage) (json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return raw, nil
	}
	var ref Reference
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, err
	}
	if ref.Input != "" {
		return values.inputs[ref.Input], nil
	}
	if ref.Variable != "" {
		return values.variables[ref.Variable], nil
	}
	result, ok := values.outputs[ref.Step]
	if !ok {
		return nil, fmt.Errorf("step %s did not run", ref.Step)
	}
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
	if ref.Pointer != nil {
		return jsonAtPointer(data, *ref.Pointer)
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
	path      string
	statsPath string
	tools     map[string]Tool
	flows     map[string]Flow
	mysql     map[string]MySQLConnection
}

func newCatalog(config Config, path string) Catalog {
	catalog := Catalog{config: config, base: filepath.Dir(path), path: path, statsPath: path + ".stats.json", tools: make(map[string]Tool), flows: make(map[string]Flow), mysql: make(map[string]MySQLConnection)}
	for _, tool := range config.Tools {
		catalog.tools[tool.Name] = tool
	}
	for _, flow := range config.Flows {
		catalog.flows[flow.Name] = flow
	}
	for _, conn := range config.MySQL {
		catalog.mysql[conn.Name] = conn
	}
	return catalog
}

func (c Catalog) call(ctx context.Context, name string, args map[string]json.RawMessage) Result {
	started := time.Now()
	var result Result
	if tool, ok := c.tools[name]; ok {
		result = c.runTool(ctx, tool, args)
	} else if flow, ok := c.flows[name]; ok {
		options, _ := ctx.Value(runOptionsKey{}).(runOptions)
		source := options.source
		if source == "" {
			source = "cli"
		}
		record := RunRecord{Name: name, At: started.UTC(), Source: source, Revision: catalogRevision(c.config)}
		var observe func(StepTrace)
		if flow.SaveDetails || options.debug {
			observe = func(step StepTrace) {
				if flow.SaveDetails {
					record.Trace = append(record.Trace, step)
				}
				if options.observe != nil {
					options.observe(step)
				}
			}
		}
		result = flow.run(ctx, c, args, observe)
		record.ElapsedMS, record.Status, record.Failed = time.Since(started).Milliseconds(), "success", result.Failed
		if result.Error != "" {
			record.Status = "failed"
		}
		if ctx.Err() != nil && result.Error != "" {
			record.Status = "cancelled"
		}
		if flow.SaveDetails {
			record.Arguments, record.Output = traceJSON(args), clipTrace(result.Stdout)
			record.ErrorOutput = clipTrace(strings.TrimSpace(result.Error + "\n" + result.Stderr))
		}
		if err := recordRun(c.path, record); err != nil {
			fmt.Fprintf(os.Stderr, "Local MCP Kit: cannot record workflow history: %v\n", err)
		}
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

func (c Catalog) runTool(ctx context.Context, tool Tool, args map[string]json.RawMessage) Result {
	if tool.Kind == "mysql" {
		return tool.runMySQL(ctx, c.path, c.mysql[tool.Connection], args)
	}
	return tool.run(ctx, c.base, args)
}

func (c Catalog) published(name string) bool {
	if tool, ok := c.tools[name]; ok {
		return !tool.LocalOnly
	}
	if flow, ok := c.flows[name]; ok {
		return !flow.LocalOnly
	}
	return false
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

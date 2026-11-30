package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"
)

var shells = []string{"cmd", "powershell", "pwsh"}

func (tool Tool) validateShell() error {
	if tool.Shell == "" && tool.Command == "" {
		return nil
	}
	if tool.Kind != "cli" || !slices.Contains(shells, tool.Shell) {
		return errors.New("shell must be cmd, powershell or pwsh on a CLI tool")
	}
	if strings.TrimSpace(tool.Command) == "" || strings.ContainsRune(tool.Command, 0) || strings.Contains(tool.Command, "{{input.") {
		return errors.New("free-form shell requires fixed command text; pass MCP parameters through stdin")
	}
	if tool.Shell == "cmd" && strings.ContainsAny(tool.Command, "\r\n") {
		return errors.New("CMD accepts a single command line; use a PowerShell mode for multiline commands")
	}
	if len(tool.Args) > 0 {
		return errors.New("free-form shell uses command text in place of an argument array")
	}
	if tool.Target != "" {
		base := filepath.Base(strings.ReplaceAll(tool.Target, "\\", "/"))
		if !strings.EqualFold(base, tool.Shell) && !strings.EqualFold(base, tool.Shell+".exe") {
			return fmt.Errorf("shell executable must be %s or %s.exe", tool.Shell, tool.Shell)
		}
	}
	return nil
}

func useUTF8PowerShell(shell, encoding string) bool {
	return shell == "powershell" && (encoding == "" || encoding == "utf-8")
}

func (tool Tool) shellLauncher() (string, []string, error) {
	if tool.Shell != "pwsh" && runtime.GOOS != "windows" {
		return "", nil, fmt.Errorf("%s is available on Windows", tool.Shell)
	}
	target := tool.Target
	if target == "" {
		target = tool.Shell
		for _, candidate := range shellLocations(tool.Shell) {
			if _, err := exec.LookPath(candidate.path); err == nil {
				target = candidate.path
				break
			}
		}
	}
	if tool.Shell == "cmd" {
		flags := []string{"/d", "/v:off"}
		// Preserve byte streams in existing CMD pipes and redirections.
		// For simple built-ins, /u preserves characters outside the OEM page.
		if tool.Encoding == "utf-16le" || (tool.Encoding == "" && !strings.ContainsAny(tool.Command, "|<>")) {
			flags = append(flags, "/u")
		}
		return target, append(flags, "/s", "/c", tool.Command), nil
	}
	script := tool.Command
	if useUTF8PowerShell(tool.Shell, tool.Encoding) {
		// A separate script block preserves the user's leading directives
		// and param block. Set the encodings only in this child process.
		code := base64.StdEncoding.EncodeToString([]byte(script))
		script = `[Console]::InputEncoding = [Console]::OutputEncoding = $OutputEncoding = [System.Text.UTF8Encoding]::new($false)
. ([scriptblock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + code + `'))))`
	}
	words := utf16.Encode([]rune(script))
	data := make([]byte, len(words)*2)
	for i, word := range words {
		binary.LittleEndian.PutUint16(data[i*2:], word)
	}
	return target, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text", "-EncodedCommand", base64.StdEncoding.EncodeToString(data)}, nil
}

type commandPlan struct {
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
	Line       string   `json:"line"`
	Cwd        string   `json:"cwd"`
	Stdin      string   `json:"stdin,omitempty"`
	Script     string   `json:"script,omitempty"`
	Shell      string   `json:"shell,omitempty"`
	Privilege  string   `json:"privilege,omitempty"`
	Problem    string   `json:"problem,omitempty"`
}

func (tool Tool) plan(base string, args map[string]json.RawMessage, substitute bool) (commandPlan, error) {
	var values map[string]argumentValue
	if substitute {
		var err error
		values, err = validateArguments(args, tool.Inputs)
		if err != nil {
			return commandPlan{}, err
		}
	}
	render := func(s string) string {
		if !substitute {
			return s
		}
		return slotPattern.ReplaceAllStringFunc(s, func(slot string) string {
			return values[slot[8:len(slot)-2]].text
		})
	}
	executable, argv, err := tool.launcher(base)
	if err != nil {
		return commandPlan{}, err
	}
	for _, template := range tool.Args {
		argv = append(argv, render(template))
	}
	plan := commandPlan{
		Executable: executable, Arguments: append([]string{}, argv...),
		Line: processCommandLine(executable, argv, tool.Shell),
		Cwd:  resolvePath(base, tool.Cwd), Stdin: render(tool.Stdin),
		Shell: tool.Shell, Script: tool.Command, Privilege: processPrivilege(),
	}
	if tool.Cwd != "" {
		if info, err := os.Stat(plan.Cwd); err != nil || !info.IsDir() {
			plan.Problem = fmt.Sprintf("工作目录不可用：%s", plan.Cwd)
		}
	}
	return plan, nil
}

type executableCandidate struct {
	path   string
	source string
}

type executableMatch struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source"`
}

func findExecutables(query, base string) []executableMatch {
	query = strings.Trim(strings.TrimSpace(query), "\"")
	matches := make([]executableMatch, 0)
	seen := map[string]bool{}
	add := func(path, source string) {
		if len(matches) >= 24 || !filepath.IsAbs(path) {
			return
		}
		key := path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
			switch strings.ToLower(filepath.Ext(path)) {
			case ".exe", ".com":
			default:
				return
			}
		}
		if !seen[key] {
			seen[key] = true
			matches = append(matches, executableMatch{filepath.Base(path), path, source})
		}
	}
	requested := executableReference(base, query)
	if strings.ContainsAny(query, "/\\") || filepath.IsAbs(query) {
		if path, err := exec.LookPath(requested); err == nil {
			add(path, "指定路径")
		}
		return matches
	}
	if query != "" {
		if path, err := exec.LookPath(query); err == nil {
			add(path, "PATH")
		}
		for _, candidate := range registeredExecutables(query) {
			if path, err := exec.LookPath(candidate.path); err == nil {
				add(path, candidate.source)
			}
		}
	}
	for _, shell := range shells {
		if query == "" || strings.Contains(shell+".exe", strings.ToLower(query)) {
			for _, candidate := range shellLocations(shell) {
				if path, err := exec.LookPath(candidate.path); err == nil {
					add(path, candidate.source)
				}
			}
		}
	}
	// The blank query shows suggestions. Searching a name also matches other
	// installed executable names without starting any discovered program.
	if query == "" {
		for _, term := range []string{"git", "python", "java", "node", "curl"} {
			if path, err := exec.LookPath(term); err == nil {
				add(path, "PATH")
			}
		}
		return matches
	}
	lowerQuery := strings.ToLower(query)
	directories := map[string]bool{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) || directories[dir] || len(matches) >= 24 {
			continue
		}
		directories[dir] = true
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, file := range files {
			if len(matches) >= 24 {
				break
			}
			if !strings.Contains(strings.ToLower(file.Name()), lowerQuery) {
				continue
			}
			if path, err := exec.LookPath(filepath.Join(dir, file.Name())); err == nil {
				add(path, "PATH")
			}
		}
	}
	return matches
}

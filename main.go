package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

//go:embed VERSION
var versionFile string

var version = strings.TrimSpace(versionFile)

const help = `Local MCP Kit — combine local programs into one stdio MCP server

Usage: local-mcp-kit [--config FILE] COMMAND

  ui [--no-open | --browser]           Open the local dashboard
  init                                 Create an empty catalog
  workspace create [DIR]               Copy the catalog into a portable workspace
  add NAME [OPTIONS] -- TARGET [ARGS]   Register an executable, .py or .jar
  flow add FILE [--replace]             Register a workflow JSON
  catalog export | apply FILE|-        Export or replace the complete catalog
  list                                 List registered tools and workflows
  remove NAME                          Remove an entry
  check                                Validate config and find executables
  run NAME [--input FILE|-]             Run with a JSON object from file or stdin
  /NAME [--input FILE|-]                Run a named tool or workflow directly
  stats                                Print local invocation statistics as JSON
  history                              Print recent workflow runs
  dependencies                         Check tool dependencies and print JSON
  pack sample|export|inspect|import     Work with portable workflow packages
  client codex|codebuddy               Print config for an MCP client
  serve                                Start the stdio MCP server
  version                              Print the version

Use "local-mcp-kit add --help" for registration options. The default catalog
is local-mcp-kit/config.json in the OS user configuration directory.
`

func main() {
	if len(os.Args) > 1 {
		attachCLIConsole()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := runCLI(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	if !errors.Is(err, errReported) {
		fmt.Fprintln(os.Stderr, err)
		if len(os.Args) == 1 {
			showDesktopError(err)
		}
	}
	os.Exit(1)
}

func runCLI(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) error {
	global := flag.NewFlagSet("local-mcp-kit", flag.ContinueOnError)
	global.SetOutput(stderr)
	showVersion := global.Bool("version", false, "print the version")
	global.Usage = func() { fmt.Fprint(out, help) }
	configPath := global.String("config", "", "catalog file path")
	if err := global.Parse(args); err != nil {
		return err
	}
	args = global.Args()
	if *showVersion {
		fmt.Fprintln(out, version)
		return nil
	}
	if len(args) == 0 && runtime.GOOS == "windows" {
		args = []string{"ui"}
	}
	if len(args) == 0 || args[0] == "help" {
		global.Usage()
		return nil
	}
	command, args := args[0], args[1:]
	if name, slash := strings.CutPrefix(command, "/"); slash && toolNamePattern.MatchString(name) {
		command, args = "run", append([]string{name}, args...)
	}
	if command == "version" {
		fmt.Fprintln(out, version)
		return nil
	}
	path, err := catalogPath(*configPath)
	if err != nil {
		return err
	}
	switch command {
	case "workspace":
		if len(args) == 0 || len(args) > 2 || args[0] != "create" {
			return errors.New("usage: workspace create [DIR]")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		dest := nearbyWorkspace(exe)
		if len(args) == 2 {
			dest, err = filepath.Abs(filepath.Join(args[1], workspaceFilename))
			if err != nil {
				return err
			}
		}
		if err := createWorkspace(path, dest); err != nil {
			return err
		}
		fmt.Fprintln(out, dest)
		return nil
	case "ui":
		return launchDashboard(ctx, path, args, out, stderr)
	case "demo":
		return runDashboardDemo(args, in, out)
	case "init":
		if len(args) != 0 {
			return errors.New("usage: init")
		}
		return initialize(path, out)
	case "add":
		return addTool(path, args, out, stderr)
	case "flow":
		return addFlow(path, args, out)
	case "catalog":
		return catalogCommand(path, args, in, out)
	case "remove":
		if len(args) != 1 {
			return errors.New("usage: remove NAME")
		}
		return removeEntry(path, args[0], out)
	case "client":
		if len(args) != 1 {
			return errors.New("usage: client codex|codebuddy")
		}
		return clientConfig(path, args[0], out)
	case "pack":
		return packCLI(path, args, in, out)
	case "history":
		if len(args) != 0 {
			return errors.New("usage: history")
		}
		runs, err := loadHistory(path + ".history.json")
		if err != nil {
			return err
		}
		return writeJSON(out, runs, true)
	case "dependencies":
		if len(args) != 0 {
			return errors.New("usage: dependencies")
		}
		cfg, err := loadConfig(path, true)
		if err != nil {
			return err
		}
		return writeJSON(out, newCatalog(cfg, path).dependencies(), true)
	case "stats":
		if len(args) != 0 {
			return errors.New("usage: stats")
		}
		stats, err := loadStats(path + ".stats.json")
		if err != nil {
			return err
		}
		return writeJSON(out, stats, true)
	case "serve":
		if len(args) != 0 {
			return errors.New("usage: serve")
		}
		return serve(ctx, path, in, out, stderr)
	case "list", "check":
		if len(args) != 0 {
			return fmt.Errorf("usage: %s", command)
		}
	case "run":
		if len(args) == 0 {
			return errors.New("usage: run NAME [--input FILE|-]")
		}
	default:
		return fmt.Errorf("unknown command %q (see --help)", command)
	}
	cfg, err := loadConfig(path, false)
	if err != nil {
		return err
	}
	catalog := newCatalog(cfg, path)
	switch command {
	case "list":
		if len(cfg.Tools)+len(cfg.Flows) == 0 {
			fmt.Fprintln(out, "No registered tools or workflows.")
		}
		for _, tool := range cfg.Tools {
			fmt.Fprintf(out, "%s\t%s\t%s\n", tool.Name, tool.Kind, tool.Description)
		}
		for _, flow := range cfg.Flows {
			fmt.Fprintf(out, "%s\tflow\t%s\n", flow.Name, flow.Description)
		}
		return nil
	case "check":
		return checkCatalog(catalog, path, out)
	default:
		return runDirect(ctx, catalog, args, in, out, stderr)
	}
}

func catalogPath(option string) (string, error) {
	if option == "" {
		option = os.Getenv("LOCAL_MCP_KIT_CONFIG")
	}
	if option == "" {
		if exe, err := os.Executable(); err == nil {
			candidate := nearbyWorkspace(exe)
			if _, err := os.Stat(candidate); err == nil {
				return candidate, nil
			} else if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		option = filepath.Join(dir, "local-mcp-kit", "config.json")
	}
	return filepath.Abs(option)
}

func withConfigLock(path string, update func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockFile(lock); err != nil {
		return err
	}
	return update()
}

func initialize(path string, out io.Writer) error {
	err := withConfigLock(path, func() error {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return fmt.Errorf("catalog already exists: %s", path)
			}
			return err
		}
		return saveConfig(path, emptyConfig())
	})
	if err == nil {
		fmt.Fprintln(out, path)
	}
	return err
}

func modify(path string, allowMissing bool, update func(*Config) error) error {
	return withConfigLock(path, func() error {
		cfg, err := loadConfig(path, allowMissing)
		if err != nil {
			return err
		}
		if err := update(&cfg); err != nil {
			return err
		}
		return saveConfig(path, cfg)
	})
}

func addTool(path string, args []string, out, stderr io.Writer) error {
	options := flag.NewFlagSet("add", flag.ContinueOnError)
	options.SetOutput(stderr)
	options.Usage = func() {
		fmt.Fprintln(stderr, "Usage: add NAME --description TEXT [OPTIONS] -- TARGET [ARGS...]")
		options.PrintDefaults()
	}
	tool := Tool{Inputs: make(map[string]Parameter)}
	options.StringVar(&tool.Title, "title", "", "optional display name, including Unicode")
	options.StringVar(&tool.Description, "description", "", "tool description shown to the model (required)")
	options.StringVar(&tool.Kind, "kind", "cli", "cli, python, or jar")
	options.StringVar(&tool.Runtime, "runtime", "", "Python or Java runtime executable")
	options.StringVar(&tool.Cwd, "cwd", "", "working directory (default: catalog directory)")
	options.StringVar(&tool.Stdin, "stdin", "", "UTF-8 stdin template")
	options.StringVar(&tool.Encoding, "encoding", "", "stdout/stderr: automatic, utf-8, gbk, gb18030, utf-16le, or utf-16be")
	options.IntVar(&tool.Timeout, "timeout", 30, "timeout in seconds (1–600)")
	options.BoolVar(&tool.SaveDetails, "save-details", false, "save run arguments and output in local history")
	replace := options.Bool("replace", false, "replace this tool if it already exists")
	options.Func("param", "required input NAME:TYPE[:DESCRIPTION] (repeatable)", func(raw string) error {
		parts := strings.SplitN(raw, ":", 3)
		if len(parts) < 2 || parts[0] == "" {
			return errors.New("expected NAME:TYPE[:DESCRIPTION]")
		}
		if _, exists := tool.Inputs[parts[0]]; exists {
			return fmt.Errorf("duplicate input %q", parts[0])
		}
		input := Parameter{Type: parts[1]}
		if len(parts) == 3 {
			input.Description = parts[2]
		}
		tool.Inputs[parts[0]] = input
		return nil
	})
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		options.Usage()
		return flag.ErrHelp
	}
	tool.Name = args[0]
	if err := options.Parse(args[1:]); err != nil {
		return err
	}
	if options.NArg() == 0 {
		return errors.New("missing target: add NAME [OPTIONS] -- TARGET [ARGS...]")
	}
	if options.NArg() == 1 && options.Arg(0) == "" {
		return errors.New("target cannot be empty")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	tool.Target = executableReference(cwd, options.Arg(0))
	if tool.Kind == "python" || tool.Kind == "jar" {
		tool.Target = resolvePath(cwd, options.Arg(0))
	}
	tool.Args = options.Args()[1:]
	tool.Runtime = executableReference(cwd, tool.Runtime)
	if tool.Cwd != "" {
		tool.Cwd = resolvePath(cwd, tool.Cwd)
	}
	if isWorkspace(path) {
		tools := []Tool{tool}
		rebaseTools(tools, filepath.Dir(path), filepath.Dir(path))
		tool = tools[0]
	}
	err = modify(path, true, func(cfg *Config) error {
		index := slices.IndexFunc(cfg.Tools, func(entry Tool) bool { return entry.Name == tool.Name })
		switch {
		case index < 0:
			cfg.Tools = append(cfg.Tools, tool)
		case *replace:
			tool.Resources = cfg.Tools[index].Resources
			tool.EntryOptions = cfg.Tools[index].EntryOptions
			cfg.Tools[index] = tool
		default:
			return fmt.Errorf("tool %q already exists; use --replace to update it", tool.Name)
		}
		return nil
	})
	if err == nil {
		fmt.Fprintf(out, "Registered %s\n", tool.Name)
	}
	return err
}

func addFlow(path string, args []string, out io.Writer) error {
	if len(args) < 2 || len(args) > 3 || args[0] != "add" || (len(args) == 3 && args[2] != "--replace") {
		return errors.New("usage: flow add FILE [--replace]")
	}
	var flow Flow
	if err := readFileJSON(args[1], &flow); err != nil {
		return err
	}
	err := modify(path, true, func(cfg *Config) error {
		index := slices.IndexFunc(cfg.Flows, func(entry Flow) bool { return entry.Name == flow.Name })
		switch {
		case index < 0:
			cfg.Flows = append(cfg.Flows, flow)
		case len(args) == 3:
			cfg.Flows[index] = flow
		default:
			return fmt.Errorf("workflow %q already exists; use --replace to update it", flow.Name)
		}
		return nil
	})
	if err == nil {
		fmt.Fprintf(out, "Registered workflow %s\n", flow.Name)
	}
	return err
}

func catalogCommand(path string, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 1 && args[0] == "export" {
		config, err := loadConfig(path, true)
		if err != nil {
			return err
		}
		return writeJSON(out, config, true)
	}
	if len(args) != 2 || args[0] != "apply" {
		return errors.New("usage: catalog export | apply FILE|-")
	}
	var config Config
	if args[1] == "-" {
		data, err := io.ReadAll(io.LimitReader(in, maxFile+1))
		if err != nil {
			return err
		}
		if len(data) > maxFile {
			return errors.New("catalog exceeds 2 MiB")
		}
		if err := strictJSON(data, &config); err != nil {
			return err
		}
	} else if err := readFileJSON(args[1], &config); err != nil {
		return err
	}
	return modify(path, true, func(current *Config) error {
		*current = config
		return nil
	})
}

func removeEntry(path, name string, out io.Writer) error {
	err := modify(path, false, func(cfg *Config) error {
		tools := len(cfg.Tools)
		flows := len(cfg.Flows)
		cfg.Tools = slices.DeleteFunc(cfg.Tools, func(entry Tool) bool { return entry.Name == name })
		cfg.Flows = slices.DeleteFunc(cfg.Flows, func(entry Flow) bool { return entry.Name == name })
		if tools == len(cfg.Tools) && flows == len(cfg.Flows) {
			return fmt.Errorf("unknown entry %q", name)
		}
		for i := range cfg.Prompts {
			if cfg.Prompts[i].Tool == name {
				cfg.Prompts[i].Tool = ""
			}
		}
		return nil
	})
	if err == nil {
		fmt.Fprintf(out, "Removed %s\n", name)
	}
	return err
}

func checkCatalog(c Catalog, path string, out io.Writer) error {
	var problems []error
	for _, dependency := range c.dependencies() {
		if dependency.Problem != "" {
			problems = append(problems, fmt.Errorf("%s: %s", dependency.Name, dependency.Problem))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	fmt.Fprintf(out, "OK: %d tools, %d workflows (%s)\n", len(c.tools), len(c.flows), path)
	return nil
}

func runDirect(ctx context.Context, catalog Catalog, args []string, in io.Reader, out, stderr io.Writer) error {
	options := flag.NewFlagSet("run", flag.ContinueOnError)
	options.SetOutput(stderr)
	input := options.String("input", "", "JSON argument object from a file, or - for stdin")
	if err := options.Parse(args[1:]); err != nil {
		return err
	}
	if options.NArg() != 0 {
		return errors.New("usage: run NAME [--input FILE|-]")
	}
	arguments := map[string]json.RawMessage{}
	switch *input {
	case "":
	case "-":
		data, err := io.ReadAll(io.LimitReader(in, maxFile+1))
		if err != nil {
			return err
		}
		if len(data) > maxFile {
			return fmt.Errorf("input exceeds %d bytes", maxFile)
		}
		if err := strictJSON(data, &arguments); err != nil {
			return err
		}
	default:
		if err := readFileJSON(*input, &arguments); err != nil {
			return err
		}
	}
	if arguments == nil {
		return errors.New("input must be a JSON object")
	}
	result := catalog.call(ctx, args[0], arguments)
	if err := writeJSON(out, result, true); err != nil {
		return err
	}
	if result.Error != "" {
		return errReported
	}
	return nil
}

func clientConfig(configPath, client string, out io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"--config", configPath, "serve"}
	switch client {
	case "codex":
		command, _ := json.Marshal(exe)
		encodedArgs, _ := json.Marshal(args)
		_, err = fmt.Fprintf(out, "[mcp_servers.local_mcp_kit]\ncommand = %s\nargs = %s\n", command, encodedArgs)
		return err
	case "codebuddy":
		entry := map[string]any{"type": "stdio", "command": exe, "args": args}
		return writeJSON(out, map[string]any{"mcpServers": map[string]any{"local_mcp_kit": entry}}, true)
	default:
		return errors.New("client must be codex or codebuddy")
	}
}

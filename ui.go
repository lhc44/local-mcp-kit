package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed ui/index.html ui/app.css ui/app.js ui/operations.js ui/commands.js ui/guide.html ui/icon.ico
var uiAssets embed.FS

var errStaleCatalog = errors.New("配置已被其他页面或命令修改。请备份当前编辑内容，刷新后再保存。")

type dashboard struct {
	path        string
	token       string
	origin      string
	host        string
	exe         string
	runs        chan struct{}
	desktopBoot chan string
}

type dashboardConfig struct {
	Config             Config `json:"config"`
	Revision           string `json:"revision"`
	Path               string `json:"path"`
	Version            string `json:"version"`
	Portable           bool   `json:"portable"`
	WindowsCredentials bool   `json:"windowsCredentials"`
}

func launchDashboard(ctx context.Context, path string, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	flags.SetOutput(stderr)
	noOpen := flags.Bool("no-open", false, "print the dashboard URL without opening a window")
	browser := flags.Bool("browser", false, "open the dashboard in your default browser")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || (*noOpen && *browser) {
		return errors.New("usage: ui [--no-open | --browser]")
	}
	native := runtime.GOOS == "windows" && !*browser && !*noOpen
	if native {
		release, err := claimDesktop(ctx)
		if err != nil || release == nil {
			return err
		}
		defer release()
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	id := make([]byte, 24)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	d := &dashboard{
		path: path, token: hex.EncodeToString(id), host: listener.Addr().String(),
		origin: "http://" + listener.Addr().String(), exe: exe, runs: make(chan struct{}, 2),
	}
	if native {
		d.desktopBoot = make(chan string, 4)
	}
	server := &http.Server{
		Handler: d.handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	uiCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer server.Close()
	stop := context.AfterFunc(uiCtx, func() { _ = server.Close() })
	defer stop()
	served := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		served <- err
		cancel()
	}()
	url := d.origin + "/#key=" + d.token
	fmt.Fprintln(out, url)
	if !*noOpen {
		if native {
			if err := openDesktop(uiCtx, url, stderr, d.desktopBoot); err != nil {
				return err
			}
			cancel()
			return <-served
		}
		if err := openDashboardBrowser(url, stderr); err != nil {
			fmt.Fprintln(stderr, "Open the dashboard URL above:", err)
		}
	}
	return <-served
}

func openDashboardBrowser(url string, stderr io.Writer) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		command = exec.Command("open", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	command.Stderr = stderr
	configureProcess(command)
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

func (d *dashboard) handler() http.Handler {
	static, err := fs.Sub(uiAssets, "ui")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /{$}", http.FileServerFS(static))
	mux.Handle("GET /app.css", http.FileServerFS(static))
	mux.Handle("GET /app.js", http.FileServerFS(static))
	mux.Handle("GET /operations.js", http.FileServerFS(static))
	mux.Handle("GET /commands.js", http.FileServerFS(static))
	mux.Handle("GET /guide.html", http.FileServerFS(static))
	mux.Handle("GET /icon.ico", http.FileServerFS(static))
	if d.desktopBoot != nil {
		mux.HandleFunc("POST /api/desktop-boot", d.signalDesktopBoot)
	}
	mux.HandleFunc("GET /api/catalog", d.getCatalog)
	mux.HandleFunc("PUT /api/catalog", d.putCatalog)
	mux.HandleFunc("GET /api/clients", d.clients)
	mux.HandleFunc("GET /api/sample", d.sample)
	mux.HandleFunc("POST /api/sample", d.installSample)
	mux.HandleFunc("POST /api/check-tool", d.checkTool)
	mux.HandleFunc("POST /api/command-preview", d.previewCommand)
	mux.HandleFunc("POST /api/validate-tool", d.validateTool)
	mux.HandleFunc("POST /api/validate-flow", d.validateFlow)
	mux.HandleFunc("GET /api/executables", d.executables)
	mux.HandleFunc("GET /api/settings", d.settings)
	mux.HandleFunc("PUT /api/settings", d.settings)
	mux.HandleFunc("POST /api/mysql/ping", d.pingMySQL)
	mux.HandleFunc("GET /api/ai-queries", d.aiQueries)
	mux.HandleFunc("POST /api/ai-query-drafts/{action}", d.changeAIQuery)
	mux.HandleFunc("POST /api/workspace", d.createWorkspace)
	mux.HandleFunc("PUT /api/mysql/password", d.setMySQLPassword)
	mux.HandleFunc("GET /api/stats", d.stats)
	mux.HandleFunc("POST /api/run", d.run)
	mux.HandleFunc("GET /api/history", d.history)
	mux.HandleFunc("DELETE /api/history", d.clearHistory)
	mux.HandleFunc("GET /api/record-storage", d.recordStorage)
	mux.HandleFunc("POST /api/record-storage/import/{kind}", d.importRecords)
	mux.HandleFunc("GET /api/mcp-log", d.mcpLog)
	mux.HandleFunc("PUT /api/mcp-log", d.mcpLog)
	mux.HandleFunc("GET /api/sql-log", d.sqlLog)
	mux.HandleFunc("GET /api/log-retention", d.logRetention)
	mux.HandleFunc("PUT /api/log-retention", d.logRetention)
	mux.HandleFunc("POST /api/logs/delete", d.deleteLogs)
	mux.HandleFunc("GET /api/dependencies", d.dependencies)
	mux.HandleFunc("GET /api/packs/sample", d.samplePack)
	mux.HandleFunc("POST /api/packs/export", d.exportPack)
	mux.HandleFunc("POST /api/packs/preview", d.previewPack)
	mux.HandleFunc("POST /api/packs/import", d.importPack)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		if r.Host != d.host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != d.origin) {
			dashboardError(w, http.StatusForbidden, errors.New("此页面仅供本机访问。"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Local-MCP-Key")), []byte(d.token)) != 1 {
			dashboardError(w, http.StatusUnauthorized, errors.New("打开程序控制台显示的完整链接以连接本地服务。"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (d *dashboard) signalDesktopBoot(w http.ResponseWriter, r *http.Request) {
	var boot struct {
		Stage string `json:"stage"`
	}
	if err := dashboardDecode(w, r, &boot); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	switch boot.Stage {
	case "ready", "painted", "error":
		select {
		case d.desktopBoot <- boot.Stage:
		default:
			dashboardError(w, http.StatusTooManyRequests, errors.New("工作台启动消息过多。"))
			return
		}
	default:
		dashboardError(w, http.StatusBadRequest, errors.New("无法识别的工作台启动状态。"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func catalogRevision(config Config) string {
	data, _ := json.Marshal(config)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d *dashboard) snapshot(cfg Config) dashboardConfig {
	return dashboardConfig{Config: cfg, Revision: catalogRevision(cfg), Path: d.path, Version: version, Portable: isWorkspace(d.path), WindowsCredentials: runtime.GOOS == "windows"}
}

func dashboardJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = writeJSON(w, v, false)
}

func dashboardError(w http.ResponseWriter, status int, err error) {
	dashboardJSON(w, status, map[string]string{"error": err.Error()})
}

func dashboardDecode(w http.ResponseWriter, r *http.Request, dest any) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFile+(64<<10)))
	if err != nil {
		return err
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return errors.New("请求需要一个 JSON 对象。")
	}
	return strictJSON(data, dest)
}

func (d *dashboard) getCatalog(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadConfig(d.path, true)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, d.snapshot(cfg))
}

func (d *dashboard) putCatalog(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Config   Config `json:"config"`
		Revision string `json:"revision"`
	}
	if err := dashboardDecode(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	err := modify(d.path, true, func(current *Config) error {
		if catalogRevision(*current) != input.Revision {
			return errStaleCatalog
		}
		if isWorkspace(d.path) {
			base := filepath.Dir(d.path)
			rebaseTools(input.Config.Tools, base, base)
		}
		*current = input.Config
		return nil
	})
	switch {
	case errors.Is(err, errStaleCatalog):
		dashboardError(w, http.StatusConflict, err)
	case err != nil:
		dashboardError(w, http.StatusUnprocessableEntity, err)
	default:
		dashboardJSON(w, http.StatusOK, d.snapshot(input.Config))
	}
}

func (d *dashboard) validateFlow(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Flow    Flow   `json:"flow"`
		Replace string `json:"replace,omitempty"`
	}
	if err := dashboardDecode(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := loadConfig(d.path, true)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	if input.Replace == "" {
		cfg.Flows = append(cfg.Flows, input.Flow)
	} else {
		found := false
		for index, flow := range cfg.Flows {
			if flow.Name == input.Replace && input.Flow.Name == input.Replace {
				cfg.Flows[index] = input.Flow
				found = true
				break
			}
		}
		if !found {
			dashboardError(w, http.StatusUnprocessableEntity, errors.New("导入的工作流名称须与当前编辑的工作流相同。"))
			return
		}
	}
	if err := cfg.validate(); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, input.Flow)
}

func (d *dashboard) clients(w http.ResponseWriter, r *http.Request) {
	output := map[string]string{}
	for _, client := range []string{"codex", "codebuddy"} {
		var buf bytes.Buffer
		if err := clientConfig(d.path, client, &buf); err != nil {
			dashboardError(w, http.StatusInternalServerError, err)
			return
		}
		output[client] = buf.String()
	}
	dashboardJSON(w, http.StatusOK, output)
}

func (d *dashboard) sample(w http.ResponseWriter, r *http.Request) {
	dashboardJSON(w, http.StatusOK, dashboardSample(d.sampleExecutable()))
}

func (d *dashboard) sampleExecutable() string {
	if isWorkspace(d.path) {
		return portableExecutable(d.exe, filepath.Dir(d.path))
	}
	return d.exe
}

func (d *dashboard) createWorkspace(w http.ResponseWriter, r *http.Request) {
	path := nearbyWorkspace(d.exe)
	if err := createWorkspace(d.path, path); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, map[string]string{"path": path})
}

func (d *dashboard) installSample(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision string `json:"revision"`
	}
	if err := dashboardDecode(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	var updated Config
	var flow string
	err := modify(d.path, true, func(current *Config) error {
		if catalogRevision(*current) != input.Revision {
			return errStaleCatalog
		}
		flow = addDashboardSample(current, d.sampleExecutable())
		updated = *current
		return nil
	})
	switch {
	case errors.Is(err, errStaleCatalog):
		dashboardError(w, http.StatusConflict, err)
	case err != nil:
		dashboardError(w, http.StatusUnprocessableEntity, err)
	default:
		dashboardJSON(w, http.StatusOK, struct {
			dashboardConfig
			Flow string `json:"flow"`
		}{d.snapshot(updated), flow})
	}
}

func (d *dashboard) checkTool(w http.ResponseWriter, r *http.Request) {
	var tool Tool
	if err := dashboardDecode(w, r, &tool); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateCommandTool(tool); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	plan, err := tool.plan(filepath.Dir(d.path), nil, false)
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	if plan.Problem != "" {
		dashboardError(w, http.StatusUnprocessableEntity, errors.New(plan.Problem))
		return
	}
	dashboardJSON(w, http.StatusOK, plan)
}

func (d *dashboard) stats(w http.ResponseWriter, r *http.Request) {
	stats, err := loadStats(d.path + ".stats.json")
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, stats)
}

func (d *dashboard) run(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Config    Config                     `json:"config"`
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
		Debug     bool                       `json:"debug,omitempty"`
	}
	if err := dashboardDecode(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	if err := input.Config.validate(); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	catalog := newCatalog(input.Config, d.path)
	if !catalog.contains(input.Name) {
		dashboardError(w, http.StatusNotFound, fmt.Errorf("找不到工具 %q。", input.Name))
		return
	}
	select {
	case d.runs <- struct{}{}:
		defer func() { <-d.runs }()
	default:
		dashboardError(w, http.StatusTooManyRequests, errors.New("已有两个试运行任务，请等待其中一个完成。"))
		return
	}
	// A new catalog can be tested before it is saved. Its default cwd is the catalog directory.
	if err := os.MkdirAll(catalog.base, 0700); err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	started := time.Now()
	options := runOptions{source: "workbench", debug: input.Debug}
	type event struct {
		Step      *StepTrace `json:"step,omitempty"`
		Result    *Result    `json:"result,omitempty"`
		ElapsedMS int64      `json:"elapsedMs"`
	}
	if input.Debug {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		flusher := http.NewResponseController(w)
		options.observe = func(step StepTrace) {
			if writeJSON(w, event{Step: &step}, false) == nil {
				_ = flusher.Flush()
			}
		}
		result := catalog.call(withRunOptions(r.Context(), options), input.Name, input.Arguments)
		_ = writeJSON(w, event{Result: &result, ElapsedMS: time.Since(started).Milliseconds()}, false)
		return
	}
	result := catalog.call(withRunOptions(r.Context(), options), input.Name, input.Arguments)
	dashboardJSON(w, http.StatusOK, event{Result: &result, ElapsedMS: time.Since(started).Milliseconds()})
}

func dashboardSample(exe string) Config {
	cfg := emptyConfig()
	input := map[string]Parameter{"text": {Type: "string", Description: "要处理的文本"}}
	cfg.Tools = []Tool{
		{Name: "normalize_text", Description: "合并多余空白，输出整理后的文本。", Kind: "cli", Target: exe,
			Args: []string{"demo", "normalize"}, Stdin: "{{input.text}}", Inputs: input},
		{Name: "word_count", Description: "按空白分词，统计文本里的词数。", Kind: "cli", Target: exe,
			Args: []string{"demo", "count"}, Stdin: "{{input.text}}", Inputs: input},
	}
	cfg.Prompts = []Prompt{{
		Name: "text_count", Description: "使用文本工作流统计词数。", Inputs: map[string]string{"text": "要统计的文本"},
		Template: "调用 MCP 工具 text_pipeline，使用下方文本作为 text 参数，并返回工具给出的词数。\n\n{{input.text}}",
	}}
	cfg.Resources = []Resource{{
		Name: "text_pipeline_help", Description: "内置文本工作流的说明。", MIMEType: "text/markdown",
		Text: "# 文本工作流\n先合并多余空白，再以空白为分隔符统计词数。\n",
	}}
	cfg.Flows = []Flow{{
		Name: "text_pipeline", Description: "先整理文本中的空白，再统计词数。", Inputs: input,
		Steps: []Step{
			{ID: "normalize", Tool: "normalize_text", With: map[string]json.RawMessage{"text": json.RawMessage(`{"input":"text"}`)}},
			{ID: "count", Tool: "word_count", With: map[string]json.RawMessage{"text": json.RawMessage(`{"step":"normalize","output":"json","field":"normalized"}`)}},
		},
	}}
	return cfg
}

func runDashboardDemo(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected a demo operation")
	}
	text, err := io.ReadAll(io.LimitReader(in, maxOutput+1))
	if err != nil {
		return err
	}
	if len(text) > maxOutput {
		return errors.New("demo input is too large")
	}
	words := strings.Fields(string(text))
	switch args[0] {
	case "normalize":
		if len(args) != 1 {
			return errors.New("normalize takes no arguments")
		}
		return writeJSON(out, map[string]string{"normalized": strings.Join(words, " ")}, false)
	case "count":
		if len(args) != 1 {
			return errors.New("count takes no arguments")
		}
		return writeJSON(out, map[string]int{"words": len(words)}, false)
	default:
		return runReconcileDemo(args, string(text), out)
	}
}

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const (
	kitExecutable  = "@local-mcp-kit"
	packFilePrefix = "@pack/"
	packRoot       = ".mcpkit-packs"
	maxPackFiles   = 32
	maxPackAssets  = 12 << 20
	maxPackSize    = 20 << 20
)

type WorkflowPack struct {
	Format  int               `json:"packVersion"`
	Catalog Config            `json:"catalog"`
	Files   map[string][]byte `json:"files,omitempty"`
}

type PackBindings struct {
	Connections map[string]string       `json:"connections,omitempty"`
	Tools       map[string]ToolLocation `json:"tools,omitempty"`
}

type ToolLocation struct {
	Target  *string `json:"target,omitempty"`
	Runtime *string `json:"runtime,omitempty"`
	Cwd     *string `json:"cwd,omitempty"`
}

type Dependency struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Command    []string `json:"command,omitempty"`
	Cwd        string   `json:"cwd,omitempty"`
	Connection string   `json:"connection,omitempty"`
	SQL        string   `json:"sql,omitempty"`
	Stdin      string   `json:"stdin,omitempty"`
	Script     string   `json:"script,omitempty"`
	Problem    string   `json:"problem,omitempty"`
}

type PackStep struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Tool string `json:"tool,omitempty"`
}

type PackPlan struct {
	Flow        string                     `json:"flow"`
	Description string                     `json:"description"`
	Example     map[string]json.RawMessage `json:"example,omitempty"`
	Steps       []PackStep                 `json:"steps"`
	Tools       []Dependency               `json:"tools"`
	Files       []string                   `json:"files"`
	Connections []string                   `json:"connections"`
	Conflicts   []string                   `json:"conflicts"`
}

func buildPack(cfg Config, path, name string, extra map[string][]byte) (WorkflowPack, error) {
	catalog := newCatalog(cfg, path)
	flow, ok := catalog.flows[name]
	if !ok {
		return WorkflowPack{}, fmt.Errorf("unknown workflow %q", name)
	}
	flow.SaveDetails = false
	pack := WorkflowPack{Format: 1, Catalog: emptyConfig(), Files: make(map[string][]byte)}
	pack.Catalog.Flows = []Flow{flow}
	total := 0
	for file, data := range extra {
		total += len(data)
		pack.Files[file] = data
	}
	if total > maxPackAssets {
		return WorkflowPack{}, errors.New("pack assets exceed 12 MiB")
	}
	names := map[string]bool{flow.Name: true}
	resources := make(map[string]bool)
	for _, ref := range flow.Resources {
		resources[ref] = true
	}
	for _, step := range flow.Steps {
		if step.Tool == "" || names[step.Tool] {
			continue
		}
		tool := catalog.tools[step.Tool]
		tool.SaveDetails = false
		names[tool.Name] = true
		for _, ref := range tool.Resources {
			resources[ref] = true
		}
		if tool.Kind == "python" || tool.Kind == "jar" {
			target := resolvePath(catalog.base, tool.Target)
			file := filepath.Base(target)
			if !validAssetName(file) {
				return WorkflowPack{}, fmt.Errorf("rename %q to a portable script or JAR filename before exporting", file)
			}
			data, err := readPackAsset(target)
			if err != nil {
				return WorkflowPack{}, fmt.Errorf("bundle %s: %w", tool.Name, err)
			}
			if prior, exists := pack.Files[file]; exists {
				if string(prior) != string(data) {
					return WorkflowPack{}, fmt.Errorf("pack contains different files named %q", file)
				}
			} else {
				total += len(data)
				if total > maxPackAssets {
					return WorkflowPack{}, errors.New("pack assets exceed 12 MiB")
				}
				pack.Files[file] = data
			}
			tool.Target = packFilePrefix + file
			if tool.Cwd == "" || samePath(resolvePath(catalog.base, tool.Cwd), filepath.Dir(target)) {
				tool.Cwd = strings.TrimSuffix(packFilePrefix, "/")
			}
		} else if tool.Kind == "cli" && strings.ContainsAny(tool.Target, "/\\") {
			if exe, err := os.Executable(); err == nil && samePath(executableReference(catalog.base, tool.Target), exe) {
				tool.Target = kitExecutable
			}
		}
		pack.Catalog.Tools = append(pack.Catalog.Tools, tool)
	}
	for _, p := range cfg.Prompts {
		if names[p.Tool] {
			pack.Catalog.Prompts = append(pack.Catalog.Prompts, p)
		}
	}
	for _, r := range cfg.Resources {
		if resources[r.Name] {
			pack.Catalog.Resources = append(pack.Catalog.Resources, r)
		}
	}
	_, err := pack.validate()
	return pack, err
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func validAssetName(name string) bool {
	if len(name) == 0 || len(name) > 128 || strings.HasPrefix(name, ".") ||
		strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") ||
		strings.ContainsAny(name, "<>:\"/\\|?*") || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	return base != "CON" && base != "PRN" && base != "AUX" && base != "NUL" && base != "CONIN$" && base != "CONOUT$" &&
		!((strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
			slices.Contains([]string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"}, base[3:]))
}

func readPackAsset(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxPackAssets {
		return nil, errors.New("asset is not a regular file or is too large")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > maxPackAssets {
		return nil, errors.New("asset is not a regular file or is too large")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPackAssets+1))
	if len(data) > maxPackAssets {
		return nil, errors.New("asset is too large")
	}
	return data, err
}

func readPack(r io.Reader) (WorkflowPack, error) {
	var pack WorkflowPack
	data, err := io.ReadAll(io.LimitReader(r, maxPackSize+1))
	if err != nil {
		return pack, err
	}
	if len(data) > maxPackSize {
		return pack, errors.New("pack exceeds 20 MiB")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	err = strictJSON(data, &pack)
	return pack, err
}

func (pack WorkflowPack) validate() ([]string, error) {
	if pack.Format != 1 || len(pack.Catalog.Flows) != 1 || len(pack.Catalog.MySQL) != 0 {
		return nil, errors.New("expected a version 1 workflow pack with exactly one workflow and no database connection credentials")
	}
	if len(pack.Files) > maxPackFiles {
		return nil, errors.New("pack contains too many assets")
	}
	seen := make(map[string]bool)
	total := 0
	for name, data := range pack.Files {
		key := strings.ToLower(name)
		if !validAssetName(name) || seen[key] {
			return nil, fmt.Errorf("invalid or duplicate asset name %q", name)
		}
		seen[key] = true
		total += len(data)
	}
	if total > maxPackAssets {
		return nil, errors.New("pack assets exceed 12 MiB")
	}
	cfg := pack.Catalog
	slots := []string{}
	for _, tool := range cfg.Tools {
		if tool.Kind == "mysql" && !slices.Contains(slots, tool.Connection) {
			slots = append(slots, tool.Connection)
			cfg.MySQL = append(cfg.MySQL, MySQLConnection{Name: tool.Connection, Host: "localhost", Database: "placeholder", User: "placeholder"})
		}
		for _, field := range []string{tool.Target, tool.Runtime} {
			if name, bundled := strings.CutPrefix(field, packFilePrefix); bundled {
				if _, ok := pack.Files[name]; !ok {
					return nil, fmt.Errorf("missing bundled asset %q", name)
				}
			}
		}
		if strings.HasPrefix(tool.Cwd, packFilePrefix) {
			return nil, errors.New("bundled working directory must be @pack")
		}
		if tool.Cwd == "@pack" && len(pack.Files) == 0 {
			return nil, errors.New("bundled working directory has no assets")
		}
	}
	return slots, cfg.validate()
}

func assetDirectory(path string, files map[string][]byte) (string, error) {
	data, err := json.Marshal(files)
	if err != nil {
		return "", err
	}
	id := sha256.Sum256(data)
	return filepath.Join(filepath.Dir(path), packRoot, fmt.Sprintf("%x", id)), nil
}

func projectPack(pack WorkflowPack, cfg Config, path string, binding PackBindings) (Config, PackPlan, string, error) {
	slots, err := pack.validate()
	if err != nil {
		return cfg, PackPlan{}, "", err
	}
	dir, err := assetDirectory(path, pack.Files)
	if err != nil {
		return cfg, PackPlan{}, "", err
	}
	payload := pack.Catalog
	flow := payload.Flows[0]
	payload.Tools = slices.Clone(payload.Tools)
	plan := PackPlan{Flow: flow.Name, Description: flow.Description, Example: flow.Example, Connections: slots}
	for _, step := range flow.Steps {
		item := traceForStep(step)
		plan.Steps = append(plan.Steps, PackStep{ID: item.ID, Kind: item.Kind, Tool: item.Tool})
	}
	rewrite := func(field string) string {
		if field == "@pack" {
			return portablePath(dir, filepath.Dir(path))
		}
		if name, ok := strings.CutPrefix(field, packFilePrefix); ok {
			return portablePath(filepath.Join(dir, name), filepath.Dir(path))
		}
		return field
	}
	current := newCatalog(cfg, path)
	flow.SaveDetails = current.flows[flow.Name].SaveDetails
	payload.Flows = []Flow{flow}
	for i := range payload.Tools {
		tool := &payload.Tools[i]
		// Recording settings belong to the receiving workspace.
		tool.SaveDetails = current.tools[tool.Name].SaveDetails
		preset := binding.Tools[tool.Name]
		if preset.Target != nil {
			tool.Target = *preset.Target
		}
		if preset.Runtime != nil {
			tool.Runtime = *preset.Runtime
		}
		if preset.Cwd != nil {
			tool.Cwd = *preset.Cwd
		}
		tool.Target, tool.Runtime, tool.Cwd = rewrite(tool.Target), rewrite(tool.Runtime), rewrite(tool.Cwd)
		if selected := binding.Connections[tool.Connection]; tool.Kind == "mysql" && selected != "" {
			tool.Connection = selected
		}
		dep := inspectToolWithFiles(*tool, current, func(path string) bool {
			if filepath.Dir(path) != dir {
				return false
			}
			_, ok := pack.Files[filepath.Base(path)]
			return ok
		}, len(pack.Files) != 0 && samePath(resolvePath(current.base, tool.Cwd), dir))
		plan.Tools = append(plan.Tools, dep)
	}
	for name := range pack.Files {
		plan.Files = append(plan.Files, name)
	}
	slices.Sort(plan.Files)
	next := cfg
	next.Tools, next.Flows = slices.Clone(cfg.Tools), slices.Clone(cfg.Flows)
	next.Prompts, next.Resources = slices.Clone(cfg.Prompts), slices.Clone(cfg.Resources)
	if current.contains(flow.Name) && !slices.ContainsFunc(cfg.Flows, func(f Flow) bool { return f.Name == flow.Name }) {
		plan.Conflicts = append(plan.Conflicts, flow.Name)
	}
	for _, tool := range payload.Tools {
		if current.contains(tool.Name) && !slices.ContainsFunc(cfg.Tools, func(t Tool) bool { return t.Name == tool.Name }) {
			plan.Conflicts = append(plan.Conflicts, tool.Name)
		}
	}
	mergePackEntries(&next.Tools, payload.Tools, func(t Tool) string { return t.Name }, &plan)
	mergePackEntries(&next.Flows, payload.Flows, func(f Flow) string { return f.Name }, &plan)
	mergePackEntries(&next.Prompts, payload.Prompts, func(p Prompt) string { return p.Name }, &plan)
	mergePackEntries(&next.Resources, payload.Resources, func(r Resource) string { return r.Name }, &plan)
	return next, plan, dir, nil
}

func mergePackEntries[T any](current *[]T, additions []T, key func(T) string, plan *PackPlan) {
	for _, entry := range additions {
		name := key(entry)
		i := slices.IndexFunc(*current, func(other T) bool { return key(other) == name })
		if i < 0 {
			*current = append(*current, entry)
			continue
		}
		a, _ := json.Marshal((*current)[i])
		b, _ := json.Marshal(entry)
		if string(a) != string(b) {
			plan.Conflicts = append(plan.Conflicts, name)
		}
	}
}

func applyPack(path, revision string, pack WorkflowPack, binding PackBindings) (Config, PackPlan, error) {
	var result Config
	var plan PackPlan
	err := withConfigLock(path, func() error {
		current, err := loadConfig(path, true)
		if err != nil {
			return err
		}
		if revision != "" && revision != catalogRevision(current) {
			return errStaleCatalog
		}
		next, preview, dir, err := projectPack(pack, current, path, binding)
		plan = preview
		if err != nil {
			return err
		}
		if len(plan.Conflicts) > 0 {
			return fmt.Errorf("pack entries conflict with existing entries: %s", strings.Join(plan.Conflicts, ", "))
		}
		connections := newCatalog(current, path).mysql
		for _, name := range plan.Connections {
			if _, ok := connections[binding.Connections[name]]; !ok {
				return fmt.Errorf("select an existing local MySQL connection for %q", name)
			}
		}
		if err := next.validate(); err != nil {
			return err
		}
		if err := installPackFiles(dir, pack.Files); err != nil {
			return err
		}
		if err := saveConfig(path, next); err != nil {
			return err
		}
		result = next
		return nil
	})
	return result, plan, err
}

func installPackFiles(dir string, files map[string][]byte) error {
	if len(files) == 0 {
		return nil
	}
	for _, folder := range []string{filepath.Dir(dir), dir} {
		err := os.Mkdir(folder, 0700)
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(folder)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe pack directory: %s", folder)
		}
	}
	for name, data := range files {
		target := filepath.Join(dir, name)
		info, err := os.Lstat(target)
		if err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("unsafe pack asset: %s", target)
			}
			prior, err := readPackAsset(target)
			if err != nil {
				return err
			}
			if string(prior) != string(data) {
				return fmt.Errorf("pack asset was modified: %s", name)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := atomicWrite(target, data); err != nil {
			return err
		}
	}
	return nil
}

// Workspace creation carries content-addressed assets alongside their catalog.
// Other tool paths retain the normal workspace rebasing behavior.
func carryPackAssets(tools []Tool, source, destination string) error {
	sourceBase := filepath.Dir(source)
	root := filepath.Join(sourceBase, packRoot)
	carried := make(map[string]string)
	for i := range tools {
		tool := &tools[i]
		if tool.Kind == "mysql" {
			continue
		}
		target := executableReference(sourceBase, tool.Target)
		if tool.Kind != "cli" {
			target = resolvePath(sourceBase, tool.Target)
		}
		runtime := executableReference(sourceBase, tool.Runtime)
		cwd := resolvePath(sourceBase, tool.Cwd)
		for _, location := range []struct {
			absolute string
			original *string
		}{
			{target, &tool.Target}, {runtime, &tool.Runtime}, {cwd, &tool.Cwd},
		} {
			relative, err := filepath.Rel(root, location.absolute)
			if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				continue
			}
			id, tail, file := strings.Cut(relative, string(filepath.Separator))
			if len(id) != sha256.Size*2 || (file && !validAssetName(tail)) {
				return fmt.Errorf("invalid managed asset path %q", relative)
			}
			old := filepath.Join(root, id)
			next, ok := carried[old]
			if !ok {
				assets, err := readManagedAssets(old)
				if err != nil {
					return err
				}
				expected, err := assetDirectory(source, assets)
				if err != nil {
					return err
				}
				if expected != old {
					return fmt.Errorf("managed pack assets were modified: %s", old)
				}
				next, err = assetDirectory(destination, assets)
				if err != nil {
					return err
				}
				if err := installPackFiles(next, assets); err != nil {
					return err
				}
				carried[old] = next
			}
			*location.original = filepath.Join(next, tail)
		}
	}
	return nil
}

func readManagedAssets(dir string) (map[string][]byte, error) {
	for _, path := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe pack directory: %s", path)
		}
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	if len(list) > maxPackFiles {
		return nil, errors.New("pack contains too many assets")
	}
	result := make(map[string][]byte)
	total := 0
	for _, item := range list {
		if !validAssetName(item.Name()) || !item.Type().IsRegular() {
			return nil, fmt.Errorf("unsafe pack asset: %s", item.Name())
		}
		data, err := readPackAsset(filepath.Join(dir, item.Name()))
		if err != nil {
			return nil, err
		}
		total += len(data)
		if total > maxPackAssets {
			return nil, errors.New("pack assets exceed 12 MiB")
		}
		result[item.Name()] = data
	}
	return result, nil
}

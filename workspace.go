package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const workspaceFilename = "local-mcp-workspace.json"

func isWorkspace(path string) bool {
	return strings.EqualFold(filepath.Base(path), workspaceFilename)
}

func nearbyWorkspace(executable string) string {
	return filepath.Join(filepath.Dir(executable), workspaceFilename)
}

func createWorkspace(source, destination string) error {
	if filepath.Clean(source) == filepath.Clean(destination) {
		return errors.New("the current catalog is already this workspace")
	}
	cfg, err := loadConfig(source, true)
	if err != nil {
		return err
	}
	return withConfigLock(destination, func() error {
		if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return fmt.Errorf("workspace already exists: %s", destination)
			}
			return err
		}
		if err := carryPackAssets(cfg.Tools, source, destination); err != nil {
			return err
		}
		rebaseTools(cfg.Tools, filepath.Dir(source), filepath.Dir(destination))
		return saveConfig(destination, cfg)
	})
}

func rebaseTools(tools []Tool, source, destination string) {
	for i := range tools {
		tool := &tools[i]
		if tool.Kind == "mysql" {
			continue
		}
		if tool.Kind == "cli" {
			tool.Target = portableExecutable(executableReference(source, tool.Target), destination)
		} else {
			tool.Target = portablePath(resolvePath(source, tool.Target), destination)
		}
		tool.Runtime = portableExecutable(executableReference(source, tool.Runtime), destination)
		if tool.Cwd != "" {
			tool.Cwd = portablePath(resolvePath(source, tool.Cwd), destination)
		}
	}
}

func portableExecutable(path, destination string) string {
	portable := portablePath(path, destination)
	if filepath.IsAbs(path) && !filepath.IsAbs(portable) && !strings.ContainsAny(portable, "/\\") {
		return "." + string(filepath.Separator) + portable
	}
	return portable
}

func portablePath(path, destination string) string {
	if !filepath.IsAbs(path) {
		return path
	}
	relative, err := filepath.Rel(destination, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return path
	}
	return relative
}

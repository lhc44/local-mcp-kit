package main

import (
	"fmt"
	"os"
)

func inspectTool(tool Tool, catalog Catalog) Dependency {
	return inspectToolWithFiles(tool, catalog, func(string) bool { return false }, false)
}

func inspectToolWithFiles(tool Tool, catalog Catalog, bundled func(string) bool, bundledCwd bool) Dependency {
	info := Dependency{Name: tool.Name, Kind: tool.Kind, Connection: tool.Connection, SQL: tool.SQL, Stdin: tool.Stdin, Script: tool.Command}
	if tool.Kind == "mysql" {
		if _, ok := catalog.mysql[tool.Connection]; !ok {
			info.Problem = "Select a local MySQL connection"
		}
		return info
	}
	info.Command = append([]string{tool.Target}, tool.Args...)
	if tool.Shell != "" && tool.Target == "" {
		info.Command[0] = tool.Shell
	}
	if tool.Kind == "python" || tool.Kind == "jar" {
		runtime := tool.Runtime
		if runtime == "" {
			runtime = "python"
			if tool.Kind == "jar" {
				runtime = "java"
			}
		}
		prefix := []string{runtime}
		if tool.Kind == "jar" {
			prefix = append(prefix, "-Dfile.encoding=UTF-8", "-jar")
		}
		info.Command = append(prefix, info.Command...)
	}
	info.Cwd = resolvePath(catalog.base, tool.Cwd)
	exe, args, err := tool.launcherWithFiles(catalog.base, bundled)
	if err != nil {
		info.Problem = err.Error()
		return info
	}
	info.Command = append(append([]string{exe}, args...), tool.Args...)
	if tool.Cwd != "" && !bundledCwd {
		if stat, err := os.Stat(info.Cwd); err != nil || !stat.IsDir() {
			info.Problem = fmt.Sprintf("working directory unavailable: %s", info.Cwd)
		}
	}
	return info
}

func (c Catalog) dependencies() []Dependency {
	items := make([]Dependency, 0, len(c.config.Tools))
	for _, tool := range c.config.Tools {
		items = append(items, inspectTool(tool, c))
	}
	return items
}

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func processCommandLine(executable string, argv []string, shell string) string {
	if shell == "cmd" {
		// cmd.exe parses the remainder of /s /c itself and expects a single
		// pair of outer quotes, independently of normal Windows argv quoting.
		return windows.EscapeArg(executable) + " " + strings.Join(argv[:len(argv)-1], " ") + " \"" + argv[len(argv)-1] + "\""
	}
	return windows.ComposeCommandLine(append([]string{executable}, argv...))
}

func configureCommandLine(cmd *exec.Cmd, plan commandPlan, encoding string) {
	if plan.Shell == "cmd" {
		cmd.SysProcAttr.CmdLine = plan.Line
	}
	if useUTF8PowerShell(plan.Shell, encoding) {
		// .NET Framework needs a console handle to set its encoding.
		// Use a private, hidden console so the caller's code page is untouched.
		cmd.SysProcAttr.CreationFlags = windows.CREATE_NEW_CONSOLE
		cmd.SysProcAttr.HideWindow = true
	}
}

func processPrivilege() string {
	if windows.GetCurrentProcessToken().IsElevated() {
		return "管理员权限"
	}
	return "普通权限"
}

func shellLocations(shell string) []executableCandidate {
	system, _ := windows.GetSystemDirectory()
	if system == "" && shell != "pwsh" {
		return nil
	}
	switch shell {
	case "cmd":
		return []executableCandidate{{filepath.Join(system, "cmd.exe"), "Windows 系统"}}
	case "powershell":
		return []executableCandidate{{filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "Windows 系统"}}
	case "pwsh":
		var items []executableCandidate
		for _, name := range []string{"ProgramW6432", "ProgramFiles", "ProgramFiles(x86)"} {
			if dir := os.Getenv(name); dir != "" {
				for _, version := range []string{"7", "7-preview"} {
					items = append(items, executableCandidate{filepath.Join(dir, "PowerShell", version, "pwsh.exe"), "PowerShell 安装目录"})
				}
			}
		}
		return items
	}
	return nil
}

func registeredExecutables(name string) []executableCandidate {
	ext := filepath.Ext(name)
	if ext == "" {
		name += ".exe"
	} else if !strings.EqualFold(ext, ".exe") && !strings.EqualFold(ext, ".com") {
		return nil
	}
	var results []executableCandidate
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		key, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\App Paths\`+name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path, kind, err := key.GetStringValue("")
		_ = key.Close()
		if err == nil && kind == registry.EXPAND_SZ {
			path, err = registry.ExpandString(path)
		}
		if path = strings.Trim(path, "\""); err == nil && filepath.IsAbs(path) {
			results = append(results, executableCandidate{path, "已注册的应用程序"})
		}
	}
	return results
}

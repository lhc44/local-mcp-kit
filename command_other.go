//go:build !windows

package main

import (
	"os/exec"
	"strings"
)

func processCommandLine(executable string, argv []string, _ string) string {
	quote := func(arg string) string {
		if arg != "" && strings.Trim(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_/.:") == "" {
			return arg
		}
		return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
	}
	parts := []string{quote(executable)}
	for _, arg := range argv {
		parts = append(parts, quote(arg))
	}
	return strings.Join(parts, " ")
}

func configureCommandLine(*exec.Cmd, commandPlan, string) {}

func processPrivilege() string { return "" }

func shellLocations(string) []executableCandidate { return nil }

func registeredExecutables(string) []executableCandidate { return nil }

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func packCLI(path string, args []string, in io.Reader, out io.Writer) error {
	usage := errors.New("usage: pack sample [mysql] | pack export FLOW [ASSET ...] | pack inspect FILE|- [SLOT=CONNECTION ...] | pack import FILE|- [SLOT=CONNECTION ...]")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "sample":
		if len(args) > 2 || (len(args) == 2 && args[1] != "mysql") {
			return usage
		}
		return writeJSON(out, orderPack(len(args) == 2), true)
	case "export":
		if len(args) < 2 || len(args) > maxPackFiles+2 {
			return usage
		}
		cfg, err := loadConfig(path, false)
		if err != nil {
			return err
		}
		files := make(map[string][]byte)
		total := 0
		for _, file := range args[2:] {
			name := filepath.Base(file)
			if _, exists := files[name]; exists {
				return fmt.Errorf("duplicate pack asset %q", name)
			}
			data, err := readPackAsset(file)
			if err != nil {
				return err
			}
			total += len(data)
			if total > maxPackAssets {
				return errors.New("pack assets exceed 12 MiB")
			}
			files[name] = data
		}
		pack, err := buildPack(cfg, path, args[1], files)
		if err != nil {
			return err
		}
		return writeJSON(out, pack, true)
	case "inspect", "import":
		if len(args) < 2 {
			return usage
		}
		if args[1] != "-" {
			file, err := os.Open(args[1])
			if err != nil {
				return err
			}
			defer file.Close()
			in = file
		}
		pack, err := readPack(in)
		if err != nil {
			return err
		}
		binding := PackBindings{Connections: make(map[string]string)}
		for _, arg := range args[2:] {
			name, selected, ok := strings.Cut(arg, "=")
			if !ok || !namePattern.MatchString(name) || !namePattern.MatchString(selected) {
				return usage
			}
			binding.Connections[name] = selected
		}
		if args[0] == "import" {
			_, plan, err := applyPack(path, "", pack, binding)
			if err != nil {
				return err
			}
			return writeJSON(out, plan, true)
		}
		cfg, err := loadConfig(path, true)
		if err != nil {
			return err
		}
		_, plan, _, err := projectPack(pack, cfg, path, binding)
		if err != nil {
			return err
		}
		return writeJSON(out, plan, true)
	default:
		return usage
	}
}

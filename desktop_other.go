//go:build !windows

package main

import (
	"context"
	"io"
)

func attachCLIConsole() {}

func showDesktopError(error) {}

func openDesktop(context.Context, string, io.Writer, <-chan string) error { return nil }

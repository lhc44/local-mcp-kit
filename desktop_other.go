//go:build !windows

package main

import (
	"context"
	"io"
)

func attachCLIConsole() {}

func showDesktopError(error) {}

func claimDesktop(context.Context) (func(), error) { return func() {}, nil }

func openDesktop(context.Context, string, io.Writer, <-chan string) error { return nil }

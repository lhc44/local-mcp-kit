//go:build linux || darwin

package main

import (
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

func lockFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX)
}

func tryLockFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func configureProcess(cmd *exec.Cmd) {}

func javaArchivePath(path string) string {
	return path
}

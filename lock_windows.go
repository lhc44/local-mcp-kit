package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unicode"

	"golang.org/x/sys/windows"
)

func lockFile(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

func tryLockFile(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func javaArchivePath(path string) string {
	if isASCII(path) {
		return path
	}
	longPath, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	size, err := windows.GetShortPathName(longPath, nil, 0)
	if err != nil || size == 0 {
		return path
	}
	buffer := make([]uint16, size)
	length, err := windows.GetShortPathName(longPath, &buffer[0], size)
	if err != nil || length == 0 || length >= size {
		return path
	}
	// Some Windows Java launchers decode their command line in the system
	// code page. An ASCII alias refers to the same file and sibling libraries.
	if shortPath := windows.UTF16ToString(buffer[:length]); isASCII(shortPath) {
		return shortPath
	}
	return path
}

func isASCII(path string) bool {
	return strings.IndexFunc(path, func(r rune) bool { return r > unicode.MaxASCII }) < 0
}

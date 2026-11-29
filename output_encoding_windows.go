package main

import (
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	encodingKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	consoleOutputCP  = encodingKernel32.NewProc("GetConsoleOutputCP")
	multiByteToWide  = encodingKernel32.NewProc("MultiByteToWideChar")
)

func decodeLegacyOutput(data []byte, shell string) (string, bool) {
	// Windows defines 0 as the current ANSI page and 1 as the OEM page.
	// CMD and other shells can use an explicitly selected console page.
	pages := []uintptr{0, 1}
	if shell != "" {
		pages = []uintptr{1, 0}
		if console, _, _ := consoleOutputCP.Call(); console != 0 {
			pages = append([]uintptr{console}, pages...)
		}
	}
	const rejectInvalid = 0x8 // MB_ERR_INVALID_CHARS
	wide := make([]uint16, len(data))
	for _, page := range pages {
		n, _, _ := multiByteToWide.Call(page, rejectInvalid,
			uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)),
			uintptr(unsafe.Pointer(&wide[0])), uintptr(len(wide)))
		if n > 0 {
			// Decode the reported range without treating embedded NUL as EOF.
			return string(utf16.Decode(wide[:n])), true
		}
	}
	return "", false
}

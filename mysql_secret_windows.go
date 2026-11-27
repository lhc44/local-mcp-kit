package main

import (
	"bytes"
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func storeMySQLPassword(path, password string) error {
	if password == "" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data := []byte(password)
	defer clear(data)
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var protected windows.DataBlob
	if err := windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &protected); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(protected.Data)))
	return atomicWrite(path, unsafe.Slice(protected.Data, protected.Size))
}

func loadMySQLPassword(path string) (string, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(content) == 0 || len(content) > 32<<10 {
		return "", errors.New("invalid local credential file")
	}
	input := windows.DataBlob{Size: uint32(len(content)), Data: &content[0]}
	var cleartext windows.DataBlob
	if err := windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &cleartext); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(cleartext.Data)))
	data := unsafe.Slice(cleartext.Data, cleartext.Size)
	defer clear(data)
	if bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("invalid local credential")
	}
	return string(data), nil
}

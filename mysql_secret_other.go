//go:build !windows

package main

import "errors"

func storeMySQLPassword(path, password string) error {
	return errors.New("local credential storage requires Windows; use an environment variable")
}

func loadMySQLPassword(path string) (string, error) {
	return "", nil
}

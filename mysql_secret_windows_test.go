package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsMySQLPasswordRoundTrip(t *testing.T) {
	catalog := filepath.Join(t.TempDir(), "config.json")
	connection := MySQLConnection{Name: "test", Host: "127.0.0.1", Database: "sample", User: "reader"}
	path := connection.secretPath(catalog)
	const secret = "sample-password-with-中文"
	if err := storeMySQLPassword(path, secret); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(secret)) {
		t.Fatal("credential file missing or contains plaintext")
	}
	loaded, err := loadMySQLPassword(path)
	if err != nil || loaded != secret {
		t.Fatal("DPAPI credential round trip failed")
	}
	connection.User = "other"
	loaded, err = loadMySQLPassword(connection.secretPath(catalog))
	if err != nil || loaded != "" {
		t.Fatal("credential crossed connection identities")
	}
	if err := storeMySQLPassword(path, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("credential was not removed")
	}
}

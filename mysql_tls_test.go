package main

import (
	"errors"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
)

func TestMySQLTLSMode(t *testing.T) {
	c := MySQLConnection{Name: "orders", Host: "172.26.1.13", Database: "sample", User: "reader"}
	if err := c.validate(); err != nil || c.tlsMode() != "verify" {
		t.Fatalf("default connection: mode=%s, error=%v", c.tlsMode(), err)
	}
	secret := c.secretPath("catalog.json")
	c.TLSMode = "disabled"
	if err := c.validate(); err != nil {
		t.Fatalf("private address was rejected: %v", err)
	}
	if c.secretPath("catalog.json") != secret {
		t.Fatal("changing TLS mode changed the password identity")
	}
	for _, host := range []string{"8.8.8.8", "db.local"} {
		c.Host = host
		if c.validate() == nil {
			t.Fatalf("unencrypted non-private address was accepted: %s", host)
		}
	}
	c.Host, c.TLSMode, c.LocalNoTLS = "::1", "", true
	if err := c.validate(); err != nil || c.tlsMode() != "disabled" {
		t.Fatalf("legacy loopback connection: mode=%s, error=%v", c.tlsMode(), err)
	}
	c.Host = "172.26.1.13"
	if c.validate() == nil {
		t.Fatal("old loopback-only configuration gained private network access")
	}
	if text := mysqlConnectionError(errors.Join(mysql.ErrNoTLS)).Error(); !strings.Contains(text, "关闭 TLS（内网）") {
		t.Fatalf("missing useful message for server without TLS: %s", text)
	}
}

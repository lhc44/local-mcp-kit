package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDailyLogRetentionAndPages(t *testing.T) {
	catalog := filepath.Join(t.TempDir(), "config.json")
	now := time.Now().UTC()
	older := logDay(now).AddDate(0, 0, -3)
	// The test owns the catalog, so the logs have no concurrent writers.
	if err := appendDailyLog(catalog, "sql", older, sqlLogEntry{At: older, SQL: "old"}); err != nil {
		t.Fatal(err)
	}
	for range logPageSize + 2 {
		if err := appendDailyLog(catalog, "sql", now, sqlLogEntry{At: now, SQL: "current"}); err != nil {
			t.Fatal(err)
		}
	}
	entries, more, err := readDailyLogPage[sqlLogEntry](catalog, "sql", 0, nil)
	if err != nil || len(entries) != logPageSize || !more {
		t.Fatalf("first page: %d %v %v", len(entries), more, err)
	}
	entries, more, err = readDailyLogPage[sqlLogEntry](catalog, "sql", logPageSize, nil)
	if err != nil || len(entries) != 3 || more || entries[2].SQL != "old" {
		t.Fatalf("second page: %+v %v %v", entries, more, err)
	}
	if err := pruneAllLogs(catalog, logDay(now).AddDate(0, 0, -2)); err != nil {
		t.Fatal(err)
	}
	entries, _, err = readDailyLogPage[sqlLogEntry](catalog, "sql", logPageSize, nil)
	if err != nil || len(entries) != 2 {
		t.Fatalf("after pruning: %+v %v", entries, err)
	}
	if err := deleteDailyLogs(catalog, "sql", time.Time{}); err != nil {
		t.Fatal(err)
	}
	store, err := dailyLogStorage(catalog, "sql")
	if err != nil || store.Bytes != 0 {
		t.Fatalf("expected empty log directory: %+v %v", store, err)
	}
}

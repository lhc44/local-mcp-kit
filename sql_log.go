package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

type sqlLogEntry struct {
	At         time.Time `json:"at"`
	Connection string    `json:"connection"`
	SQL        string    `json:"sql"`
	ElapsedMS  int64     `json:"elapsedMs"`
	RowCount   *int      `json:"rowCount,omitempty"`
	Error      string    `json:"error,omitempty"`
}

func recordSQLCall(catalog, connection, query string, started time.Time, result Result) {
	entry := sqlLogEntry{
		At: started.UTC(), Connection: connection, SQL: query, ElapsedMS: time.Since(started).Milliseconds(),
		RowCount: result.rowCount, Error: clipTrace(result.Error),
	}
	err := withConfigLock(logRoot(catalog), func() error {
		return appendDailyLog(catalog, "sql", entry.At, entry)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Local MCP Kit: cannot record SQL log: %v\n", err)
	}
}

func (d *dashboard) sqlLog(w http.ResponseWriter, r *http.Request) {
	offset, err := logOffset(r)
	if err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return
	}
	var entries []sqlLogEntry
	var more bool
	err = withConfigLock(logRoot(d.path), func() error {
		if _, err := checkLogRetention(d.path, time.Now()); err != nil {
			return err
		}
		var err error
		entries, more, err = readDailyLogPage[sqlLogEntry](d.path, "sql", offset, nil)
		return err
	})
	if err != nil {
		dashboardError(w, http.StatusInternalServerError, err)
		return
	}
	dashboardJSON(w, http.StatusOK, struct {
		Entries []sqlLogEntry `json:"entries"`
		More    bool          `json:"more,omitempty"`
	}{entries, more})
}

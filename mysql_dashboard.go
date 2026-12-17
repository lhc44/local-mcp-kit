package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

type dashboardMySQLRequest struct {
	Connection MySQLConnection `json:"connection"`
	Password   string          `json:"password"`
}

func (d *dashboard) readMySQLRequest(w http.ResponseWriter, r *http.Request) (dashboardMySQLRequest, bool) {
	var input dashboardMySQLRequest
	if err := dashboardDecode(w, r, &input); err != nil {
		dashboardError(w, http.StatusBadRequest, err)
		return input, false
	}
	if len(input.Password) > 4096 || strings.ContainsRune(input.Password, 0) {
		dashboardError(w, http.StatusBadRequest, errors.New("invalid password length or content"))
		return input, false
	}
	if err := input.Connection.validate(); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return input, false
	}
	return input, true
}

func (d *dashboard) pingMySQL(w http.ResponseWriter, r *http.Request) {
	input, ok := d.readMySQLRequest(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	db, err := input.Connection.open(d.path, input.Password)
	if err == nil {
		defer db.Close()
		if input.Connection.AIReadOnly && !input.Connection.AICrossDatabase {
			conn, connErr := db.Conn(ctx)
			err = connErr
			if connErr == nil {
				defer conn.Close()
				err = checkDatabaseReadOnlyGrants(ctx, conn, input.Connection.Database)
			}
		} else {
			err = db.PingContext(ctx)
		}
	}
	if err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, mysqlConnectionError(err))
		return
	}
	dashboardJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *dashboard) setMySQLPassword(w http.ResponseWriter, r *http.Request) {
	input, ok := d.readMySQLRequest(w, r)
	if !ok {
		return
	}
	if err := input.Connection.savePassword(d.path, input.Password); err != nil {
		dashboardError(w, http.StatusUnprocessableEntity, err)
		return
	}
	dashboardJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

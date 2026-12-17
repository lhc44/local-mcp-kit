package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	mysql "github.com/go-sql-driver/mysql"
)

const (
	defaultQueryRows  = 200
	defaultQueryBytes = 64 << 10
)

var mysqlHost = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)
var variableName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)
var readStatement = regexp.MustCompile(`(?i)^(select|with)\b`)

type MySQLConnection struct {
	Name            string        `json:"name"`
	Host            string        `json:"host"`
	Port            int           `json:"port,omitempty"`
	Database        string        `json:"database"`
	User            string        `json:"user"`
	PasswordEnv     string        `json:"passwordEnv,omitempty"`
	LocalNoTLS      bool          `json:"localNoTls,omitempty"`
	TLSMode         string        `json:"tlsMode,omitempty"`
	AIReadOnly      bool          `json:"aiReadOnly,omitempty"`
	AICrossDatabase bool          `json:"aiCrossDatabase,omitempty"`
	AIQueryLimits   aiQueryLimits `json:"aiQueryLimits,omitzero"`
}

func (c MySQLConnection) validate() error {
	ip := net.ParseIP(c.Host)
	if !namePattern.MatchString(c.Name) || (ip == nil && !mysqlHost.MatchString(c.Host)) {
		return errors.New("connection name or host is invalid")
	}
	if c.Port < 0 || c.Port > 65535 {
		return errors.New("port must be 1–65535, or 0 for 3306")
	}
	if strings.TrimSpace(c.Database) == "" || strings.ContainsRune(c.Database, 0) ||
		strings.TrimSpace(c.User) == "" || strings.ContainsRune(c.User, 0) {
		return errors.New("database and user are required")
	}
	if c.PasswordEnv != "" && !variableName.MatchString(c.PasswordEnv) {
		return errors.New("invalid password environment variable name")
	}
	switch c.tlsMode() {
	case "verify":
	case "disabled":
		if c.TLSMode == "" && c.LocalNoTLS && !ip.IsLoopback() {
			return errors.New("legacy localNoTls requires a loopback IP")
		}
		if !ip.IsPrivate() && !ip.IsLoopback() {
			return errors.New("关闭 TLS 时需填写内网 IP 或回环 IP，例如 172.16.0.10 或 127.0.0.1。")
		}
	default:
		return fmt.Errorf("unknown MySQL TLS mode %q", c.TLSMode)
	}
	if err := c.AIQueryLimits.validate(); err != nil {
		return err
	}
	if c.AIReadOnly {
		return validateAIReadOnlyDatabase(c.Database)
	}
	return nil
}

func (c MySQLConnection) tlsMode() string {
	if c.TLSMode != "" {
		return c.TLSMode
	}
	if c.LocalNoTLS {
		return "disabled"
	}
	return "verify"
}

func (c MySQLConnection) secretPath(catalog string) string {
	return c.credentialPath(catalog, false)
}

func (c MySQLConnection) credentialPath(catalog string, legacyLocal bool) string {
	if c.Port == 0 {
		c.Port = 3306
	}
	c.PasswordEnv, c.AIReadOnly, c.AIQueryLimits = "", false, aiQueryLimits{}
	c.AICrossDatabase = false
	c.TLSMode, c.LocalNoTLS = "", legacyLocal
	identity, _ := json.Marshal(c)
	return filepath.Join(catalog+".mysql", fmt.Sprintf("%x.dat", sha256.Sum256(identity)))
}

func (c MySQLConnection) loadPassword(catalog string) (string, error) {
	password, err := loadMySQLPassword(c.secretPath(catalog))
	if err == nil && password == "" && net.ParseIP(c.Host).IsLoopback() {
		return loadMySQLPassword(c.credentialPath(catalog, true))
	}
	return password, err
}

func (c MySQLConnection) savePassword(catalog, password string) error {
	if err := storeMySQLPassword(c.secretPath(catalog), password); err != nil {
		return err
	}
	if net.ParseIP(c.Host).IsLoopback() {
		return storeMySQLPassword(c.credentialPath(catalog, true), "")
	}
	return nil
}

func mysqlConnectionError(err error) error {
	if errors.Is(err, mysql.ErrNoTLS) {
		return errors.New("服务端没有启用 TLS。可信内网连接可在此连接的 TLS 模式中选择「关闭 TLS（内网）」后重试。")
	}
	return err
}

func (c MySQLConnection) open(catalog string, override string) (*sql.DB, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	port := c.Port
	if port == 0 {
		port = 3306
	}
	cfg.Addr = net.JoinHostPort(c.Host, strconv.Itoa(port))
	cfg.User = c.User
	cfg.DBName = c.Database
	if override != "" {
		cfg.Passwd = override
	} else if c.PasswordEnv != "" {
		var present bool
		cfg.Passwd, present = os.LookupEnv(c.PasswordEnv)
		if !present {
			return nil, fmt.Errorf("missing password environment variable %s", c.PasswordEnv)
		}
	} else {
		var err error
		cfg.Passwd, err = c.loadPassword(catalog)
		if err != nil {
			return nil, fmt.Errorf("could not read local MySQL password: %w", err)
		}
	}
	cfg.TLSConfig = "true"
	if c.tlsMode() == "disabled" {
		cfg.TLSConfig = "false"
	}
	cfg.Timeout = 5 * time.Second
	cfg.MultiStatements = false
	if err := cfg.Apply(mysql.Charset("utf8mb4", "")); err != nil {
		return nil, err
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	return db, nil
}

func (tool Tool) validateMySQL(aiManaged bool) error {
	if tool.Target != "" || tool.Runtime != "" || tool.Stdin != "" || tool.Cwd != "" || tool.Encoding != "" || len(tool.Args) != 0 {
		return errors.New("MySQL query cannot use command-launch fields")
	}
	if !namePattern.MatchString(tool.Connection) || !readStatement.MatchString(strings.TrimSpace(tool.SQL)) ||
		strings.ContainsRune(tool.SQL, 0) {
		return errors.New("MySQL requires a saved connection and a SELECT or WITH query")
	}
	if !aiManaged && len(tool.SQL) > maxOutput {
		return errors.New("MySQL requires a SELECT or WITH query up to 64 KiB")
	}
	used := make(map[string]bool)
	for _, name := range tool.Bind {
		if _, ok := tool.Inputs[name]; !ok {
			return fmt.Errorf("unknown SQL parameter %q", name)
		}
		used[name] = true
	}
	for name := range tool.Inputs {
		if !used[name] {
			return fmt.Errorf("SQL parameter %q is missing from the binding order", name)
		}
	}
	if !aiManaged && len(tool.Bind) > 128 {
		return errors.New("MySQL supports at most 128 bound parameters")
	}
	if (tool.MaxRows != nil && *tool.MaxRows < 0) || (tool.MaxResultBytes != nil && *tool.MaxResultBytes < 0) {
		return errors.New("maxRows and maxResultBytes must be non-negative; 0 disables the limit")
	}
	return validateTimeout(tool.Timeout)
}

func mysqlToolArguments(tool Tool, arguments map[string]json.RawMessage) ([]any, error) {
	values, err := validateArguments(arguments, tool.Inputs)
	if err != nil {
		return nil, err
	}
	bound := make([]any, 0, len(tool.Bind))
	for _, name := range tool.Bind {
		argument, provided := values[name]
		if !provided {
			bound = append(bound, nil)
			continue
		}
		value := argument.text
		switch tool.Inputs[name].Type {
		case "integer":
			number, _ := strconv.ParseInt(value, 10, 64)
			bound = append(bound, number)
		case "number":
			number, _ := strconv.ParseFloat(value, 64)
			bound = append(bound, number)
		case "boolean":
			bound = append(bound, value == "true")
		default:
			bound = append(bound, value)
		}
	}
	return bound, nil
}

func (tool Tool) runMySQL(ctx context.Context, catalog string, connection MySQLConnection, arguments map[string]json.RawMessage) Result {
	if !readStatement.MatchString(strings.TrimSpace(tool.SQL)) {
		return failure(errors.New("expected a SELECT or WITH query"))
	}
	bound, err := mysqlToolArguments(tool, arguments)
	if err != nil {
		return failure(err)
	}
	ctx, cancel := context.WithTimeout(ctx, duration(tool.Timeout, 20))
	defer cancel()
	maxRows, maxBytes := defaultQueryRows, defaultQueryBytes
	if tool.MaxRows != nil {
		maxRows = *tool.MaxRows
	}
	if tool.MaxResultBytes != nil {
		maxBytes = *tool.MaxResultBytes
	}
	return executeMySQL(ctx, catalog, connection, tool.SQL, bound, maxRows, maxBytes, false)
}

func executeMySQL(ctx context.Context, catalog string, connection MySQLConnection, query string, args []any, maxRows, maxBytes int, aiQuery bool) (out Result) {
	started := time.Now()
	defer func() { recordSQLCall(catalog, connection.Name, query, started, out) }()
	db, err := connection.open(catalog, "")
	if err != nil {
		return failure(err)
	}
	defer db.Close()
	physical, err := db.Conn(ctx)
	if err != nil {
		return failure(mysqlConnectionError(err))
	}
	defer physical.Close()
	if aiQuery {
		if connection.AICrossDatabase {
			err = checkCrossDatabaseSQL(ctx, physical, query)
		} else {
			err = checkDatabaseReadOnlyGrants(ctx, physical, connection.Database)
		}
		if err != nil {
			return failure(err)
		}
	}
	tx, err := physical.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return failure(mysqlConnectionError(err))
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return failure(err)
	}
	defer stmt.Close()
	rows, err := stmt.QueryContext(ctx, args...)
	if err != nil {
		return failure(err)
	}
	defer rows.Close()
	columns, err := rows.ColumnTypes()
	if err != nil {
		return failure(err)
	}
	result, count, err := mysqlRows(rows, columns, maxRows, maxBytes)
	if err != nil {
		return failure(err)
	}
	schema := make([]queryColumn, len(columns))
	for i, column := range columns {
		schema[i] = queryColumn{Name: column.Name(), Type: column.DatabaseTypeName()}
	}
	return Result{Stdout: string(result), ExitCode: 0, mysqlQuery: true, queryColumns: schema, rowCount: &count}
}

func mysqlRows(rows *sql.Rows, columns []*sql.ColumnType, maxRows, maxBytes int) ([]byte, int, error) {
	seen := make(map[string]bool)
	for _, col := range columns {
		if seen[col.Name()] {
			return nil, 0, fmt.Errorf("duplicate column %q; use distinct aliases", col.Name())
		}
		seen[col.Name()] = true
	}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	records := make([]json.RawMessage, 0)
	size := 0
	for rows.Next() {
		if maxRows > 0 && len(records) == maxRows {
			return nil, 0, fmt.Errorf("query returned more than %d rows; use LIMIT or change maxRows", maxRows)
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, 0, err
		}
		record := make(map[string]any, len(columns))
		for i, value := range values {
			if raw, ok := value.([]byte); ok {
				if columns[i].DatabaseTypeName() == "DECIMAL" && json.Valid(raw) {
					value = json.Number(string(raw))
				} else if utf8.Valid(raw) {
					value = string(raw)
				}
			}
			record[columns[i].Name()] = value
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			return nil, 0, err
		}
		if maxBytes > 0 {
			size += len(encoded) + 1
			if len(records) == 0 {
				size += len(encoded)
			}
			if size > maxBytes {
				return nil, 0, querySizeError(maxBytes)
			}
		}
		records = append(records, encoded)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var first json.RawMessage
	if len(records) > 0 {
		first = records[0]
	}
	data, err := json.Marshal(map[string]any{"rows": records, "row_count": len(records), "first": first})
	if maxBytes > 0 && len(data) > maxBytes {
		return nil, 0, querySizeError(maxBytes)
	}
	return data, len(records), err
}

func querySizeError(maxBytes int) error {
	return fmt.Errorf("query result exceeds %d bytes; select fewer rows or columns or change maxResultBytes", maxBytes)
}

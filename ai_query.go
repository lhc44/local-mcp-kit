package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type aiQueryLimits struct {
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	MaxRows        int `json:"maxRows,omitempty"`
	MaxResultBytes int `json:"maxResultBytes,omitempty"`
	MaxSQLBytes    int `json:"maxSQLBytes,omitempty"`
	MaxParameters  int `json:"maxParameters,omitempty"`
}

func (limits aiQueryLimits) validate() error {
	if limits.TimeoutSeconds < 0 || limits.MaxRows < 0 || limits.MaxResultBytes < 0 ||
		limits.MaxSQLBytes < 0 || limits.MaxParameters < 0 {
		return errors.New("AI 查询限制必须是非负整数，0 表示不限")
	}
	if int64(limits.TimeoutSeconds) > math.MaxInt64/int64(time.Second) {
		return errors.New("AI 查询超时秒数超出可表示范围")
	}
	return nil
}

type queryColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func validateAIReadOnlyDatabase(database string) error {
	switch strings.ToLower(database) {
	case "mysql", "sys", "performance_schema", "information_schema":
		return errors.New("AI 查询只能使用业务数据库")
	}
	if !validAIIdentifier(database) {
		return errors.New("AI 查询的数据库名无效")
	}
	return nil
}

func validAIIdentifier(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && utf8.RuneCountInString(name) <= 64 &&
		!strings.ContainsAny(name, ".\x00\r\n")
}

func validateAIQuery(connection MySQLConnection, query string, parameterCount int) error {
	if !connection.AIReadOnly {
		return errors.New("该连接尚未开放 AI 整库只读")
	}
	if strings.ContainsRune(query, 0) || !readStatement.MatchString(strings.TrimSpace(query)) {
		return errors.New("请输入一条 MySQL SELECT 或 WITH 查询")
	}
	limits := connection.AIQueryLimits
	if limits.MaxSQLBytes > 0 && len(query) > limits.MaxSQLBytes {
		return fmt.Errorf("SQL 文本超过此连接设置的 %d 字节上限", limits.MaxSQLBytes)
	}
	if limits.MaxParameters > 0 && parameterCount > limits.MaxParameters {
		return fmt.Errorf("绑定参数超过此连接设置的 %d 个上限", limits.MaxParameters)
	}
	return nil
}

// SHOW GRANTS without FOR includes mandatory roles. Inspect privileges on the
// same physical connection that will execute the query.
func checkReadOnlyGrants(ctx context.Context, conn *sql.Conn, connection MySQLConnection) error {
	grants, err := readMySQLGrants(ctx, conn, "SHOW GRANTS")
	if err != nil {
		return fmt.Errorf("无法确认 MySQL 账号的只读授权: %w", err)
	}
	if connection.AICrossDatabase {
		return checkCrossDatabaseGrants(ctx, conn, grants)
	}
	database := connection.Database
	if databaseReadOnlyGrants(database, grants, false) {
		return nil
	}
	// MySQL with partial_revokes treats otherwise unescaped _ and % as
	// literal database-name characters. Only accept that form when enabled.
	if strings.ContainsAny(database, "_%") && databaseReadOnlyGrants(database, grants, true) {
		var partialRevokes bool
		if conn.QueryRowContext(ctx, "SELECT @@GLOBAL.partial_revokes").Scan(&partialRevokes) == nil && partialRevokes {
			return nil
		}
	}
	return errors.New("AI 整库只读需要专用 MySQL 账号，只给目标数据库授予 SELECT。请检查是否有其他库的权限、角色、全局权限或未转义的库名通配符")
}

func readMySQLGrants(ctx context.Context, conn *sql.Conn, statement string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, statement)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var grants []string
	for rows.Next() {
		var grant string
		if err := rows.Scan(&grant); err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	return grants, rows.Err()
}

func databaseReadOnlyGrants(database string, grants []string, literal bool) bool {
	if !literal {
		database = strings.NewReplacer("_", "\\_", "%", "\\%").Replace(database)
	}
	target := "GRANT SELECT ON " + string('`') + strings.ReplaceAll(database, string('`'), string('`')+string('`')) + string('`') + ".* TO "
	found := false
	for _, grant := range grants {
		if strings.HasSuffix(grant, " WITH GRANT OPTION") {
			return false
		}
		switch {
		case strings.HasPrefix(grant, "GRANT USAGE ON *.* TO "):
		case strings.HasPrefix(grant, target):
			found = true
		default:
			return false
		}
	}
	return found
}

const mysqlGrantColumn = "`(?:[^`]|``)+`"
const mysqlGrantRolePart = "`(?:[^`\\\\\\x00]|``)*`"
const mysqlGrantRole = mysqlGrantRolePart + "@" + mysqlGrantRolePart
const mysqlReadPrivilege = "(?:SELECT(?: \\(" + mysqlGrantColumn + "(?:, *" + mysqlGrantColumn + ")*\\))?|SHOW VIEW|SHOW DATABASES)"

var mysqlReadGrant = regexp.MustCompile("^GRANT (" + mysqlReadPrivilege + "(?:, *" + mysqlReadPrivilege + ")*) ON ")
var mysqlSelectPrivilege = regexp.MustCompile("(?:^|, *)SELECT(?:[ ,]|$)")
var mysqlRoleGrant = regexp.MustCompile("^GRANT (" + mysqlGrantRole + "(?:, *" + mysqlGrantRole + ")*) TO " + mysqlGrantRole + "$")
var mysqlPrivilegeName = regexp.MustCompile("^[A-Z][A-Z0-9_ ]*$")

func checkCrossDatabaseGrants(ctx context.Context, conn *sql.Conn, grants []string) error {
	hasSelect, roles, err := inspectCrossDatabaseGrants(grants)
	if err != nil {
		return err
	}
	if len(roles) > 0 {
		// Role tokens are validated MySQL account identifiers emitted by SHOW GRANTS.
		// USING asks MySQL to expand inherited permissions without activating roles.
		expanded, err := readMySQLGrants(ctx, conn, "SHOW GRANTS FOR CURRENT_USER USING "+strings.Join(roles, ", "))
		if err != nil {
			return errors.New("AI 跨库只读无法展开账号的角色授权，请使用 MySQL 支持的只读角色或直接授予 SELECT")
		}
		hasSelect, _, err = inspectCrossDatabaseGrants(expanded)
		if err != nil {
			return err
		}
	}
	if !hasSelect {
		return errors.New("AI 跨库只读未发现 SELECT 授权，请检查当前账号的权限")
	}
	return nil
}

func inspectCrossDatabaseGrants(grants []string) (hasSelect bool, roles []string, err error) {
	for _, grant := range grants {
		if strings.Contains(grant, " WITH GRANT OPTION") || strings.Contains(grant, " WITH ADMIN OPTION") {
			return false, nil, errors.New("AI 跨库只读需要专用 MySQL 账号，当前账号带有转授权权限")
		}
		switch {
		case strings.HasPrefix(grant, "GRANT USAGE ON *.* TO "):
			continue
		case strings.HasPrefix(grant, "REVOKE "):
			// MySQL partial revokes reduce the effective privilege scope.
			continue
		}
		if parts := mysqlReadGrant.FindStringSubmatch(grant); parts != nil {
			hasSelect = hasSelect || mysqlSelectPrivilege.MatchString(parts[1])
			continue
		}
		if parts := mysqlRoleGrant.FindStringSubmatch(grant); parts != nil {
			roles = append(roles, parts[1])
			continue
		}
		privileges, _, ok := strings.Cut(strings.TrimPrefix(grant, "GRANT "), " ON ")
		if ok && len(privileges) <= 150 {
			for _, item := range strings.Split(privileges, ",") {
				name := strings.TrimSpace(item)
				switch name {
				case "SELECT", "SHOW VIEW", "SHOW DATABASES":
					continue
				}
				if mysqlPrivilegeName.MatchString(name) {
					return false, nil, fmt.Errorf("AI 跨库只读需要专用 MySQL 账号，当前授权含有 %s 权限", name)
				}
			}
		}
		return false, nil, errors.New("AI 跨库只读需要专用 MySQL 账号，当前授权格式无法确认为只读")
	}
	return hasSelect, roles, nil
}

func (c Catalog) aiConnection(name string) (MySQLConnection, error) {
	connection, found := c.mysql[name]
	if !found || !connection.AIReadOnly {
		return MySQLConnection{}, errors.New("该 MySQL 连接未开放 AI 查询")
	}
	return connection, nil
}

// All processes sharing this catalog use the same nonblocking query lock.
func (c Catalog) aiQuerySlot(connection string) (*os.File, error) {
	path := c.path + ".mysql-" + connection + ".query.lock"
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := tryLockFile(file); err != nil {
		file.Close()
		return nil, fmt.Errorf("该连接正在执行查询或无法取得查询锁，请稍后重试: %w", err)
	}
	return file, nil
}

func aiQueryArguments(parameters []json.RawMessage) ([]any, error) {
	values := make([]any, len(parameters))
	for i, raw := range parameters {
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		switch v := value.(type) {
		case nil, bool, string:
			values[i] = v
		case json.Number:
			if n, err := v.Int64(); err == nil {
				values[i] = n
			} else if n, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
				values[i] = n
			} else {
				// Keep exact decimal text for queries using CAST(... AS DECIMAL).
				values[i] = v.String()
			}
		default:
			return nil, errors.New("参数只接受字符串、数字、布尔值或 null")
		}
	}
	return values, nil
}

func (c Catalog) executeAIQuery(ctx context.Context, connection MySQLConnection, query string, args []any) Result {
	if err := validateAIQuery(connection, query, len(args)); err != nil {
		return failure(err)
	}
	slot, err := c.aiQuerySlot(connection.Name)
	if err != nil {
		return failure(err)
	}
	defer slot.Close()
	limits := connection.AIQueryLimits
	if limits.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(limits.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	return executeMySQL(ctx, c.path, connection, query, args, limits.MaxRows, limits.MaxResultBytes, true)
}

type aiDatabaseDescription struct {
	Connection    string `json:"connection"`
	Database      string `json:"database"`
	Table         string `json:"table"`
	ListDatabases bool   `json:"list_databases"`
	Offset        int    `json:"offset"`
}

func (c Catalog) describeAIQuery(ctx context.Context, connection MySQLConnection, input aiDatabaseDescription) (any, error) {
	database := input.Database
	if input.ListDatabases && (database != "" || input.Table != "") {
		return nil, errors.New("列出数据库时请省略 database 和 table")
	}
	if database == "" {
		database = connection.Database
	}
	if (input.ListDatabases || database != connection.Database) && !connection.AICrossDatabase {
		return nil, errors.New("该连接尚未开启 AI 跨库只读")
	}
	if !validAIIdentifier(database) {
		return nil, errors.New("数据库名称无效")
	}
	if input.Table != "" && !validAIIdentifier(input.Table) {
		return nil, errors.New("表或视图名称无效")
	}
	if input.Offset < 0 || input.Offset > 1000000 {
		return nil, errors.New("元数据分页位置超出范围")
	}
	slot, err := c.aiQuerySlot(connection.Name)
	if err != nil {
		return nil, err
	}
	defer slot.Close()
	db, err := connection.open(c.path, "")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	physical, err := db.Conn(ctx)
	if err != nil {
		return nil, mysqlConnectionError(err)
	}
	defer physical.Close()
	if err := checkReadOnlyGrants(ctx, physical, connection); err != nil {
		return nil, err
	}
	tx, err := physical.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, mysqlConnectionError(err)
	}
	defer tx.Rollback()
	if input.ListDatabases {
		return describeAIDatabases(ctx, tx, input.Offset)
	}
	return describeAIColumns(ctx, tx, database, input.Table, input.Offset)
}

const aiDescriptionPageSize = 100

func describeAIDatabases(ctx context.Context, tx *sql.Tx, offset int) (any, error) {
	rows, err := tx.QueryContext(ctx, "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA ORDER BY BINARY SCHEMA_NAME LIMIT ? OFFSET ?",
		aiDescriptionPageSize+1, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := struct {
		Databases  []string `json:"databases"`
		NextOffset int      `json:"next_offset,omitempty"`
	}{Databases: make([]string, 0)}
	for rows.Next() {
		if len(result.Databases) == aiDescriptionPageSize {
			result.NextOffset = offset + aiDescriptionPageSize
			break
		}
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		result.Databases = append(result.Databases, name)
	}
	return result, rows.Err()
}

func describeAIColumns(ctx context.Context, tx *sql.Tx, database, table string, offset int) (any, error) {
	query := "SELECT TABLE_NAME, COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_KEY, LEFT(COLUMN_COMMENT, 256) FROM information_schema.COLUMNS WHERE BINARY TABLE_SCHEMA = ?"
	args := []any{database}
	if table != "" {
		query += " AND BINARY TABLE_NAME = ?"
		args = append(args, table)
	}
	query += " ORDER BY BINARY TABLE_NAME, ORDINAL_POSITION LIMIT ? OFFSET ?"
	args = append(args, aiDescriptionPageSize+1, offset)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type column struct {
		Table    string `json:"table"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Nullable bool   `json:"nullable"`
		Key      string `json:"key,omitempty"`
		Comment  string `json:"comment,omitempty"`
	}
	result := struct {
		Database   string   `json:"database"`
		Columns    []column `json:"columns"`
		NextOffset int      `json:"next_offset,omitempty"`
	}{Database: database, Columns: make([]column, 0)}
	for rows.Next() {
		if len(result.Columns) == aiDescriptionPageSize {
			result.NextOffset = offset + aiDescriptionPageSize
			break
		}
		var item column
		var nullable string
		if err := rows.Scan(&item.Table, &item.Name, &item.Type, &nullable, &item.Key, &item.Comment); err != nil {
			return nil, err
		}
		item.Nullable = nullable == "YES"
		result.Columns = append(result.Columns, item)
	}
	return result, rows.Err()
}

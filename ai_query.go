package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vitess.io/vitess/go/vt/sqlparser"
)

const maxAISQL = 16 << 10

type aiQueryPolicy struct {
	Scope          string   `json:"scope"`
	Tables         []string `json:"tables,omitempty"`
	Publishing     string   `json:"publishing,omitempty"`
	Timeout        int      `json:"timeoutSeconds,omitempty"`
	MaxRows        int      `json:"maxRows,omitempty"`
	MaxResultBytes int      `json:"maxResultBytes,omitempty"`
}

type queryColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func (p aiQueryPolicy) validate(database string) error {
	switch strings.ToLower(database) {
	case "mysql", "sys", "performance_schema", "information_schema":
		return errors.New("AI 查询只能使用业务数据库")
	}
	switch p.Scope {
	case "database":
		if len(p.Tables) != 0 {
			return errors.New("整库权限与指定表权限只能选择一种")
		}
	case "tables":
		if len(p.Tables) == 0 || len(p.Tables) > 128 {
			return errors.New("指定表模式需要填写 1 至 128 个表或视图名")
		}
		seen := make(map[string]bool)
		for _, name := range p.Tables {
			if !validAIIdentifier(name) || seen[name] {
				return fmt.Errorf("无效或重复的表名 %q", name)
			}
			seen[name] = true
		}
	default:
		return errors.New("AI 查询授权范围无效")
	}
	if !validAIIdentifier(database) || !slices.Contains([]string{"", "review", "auto"}, p.Publishing) ||
		p.Timeout < 0 || p.Timeout > 120 || p.MaxRows < 0 || p.MaxRows > 5000 ||
		p.MaxResultBytes < 0 || p.MaxResultBytes > 256<<10 {
		return errors.New("AI 查询的数据库名、发布方式或限额无效")
	}
	return nil
}

func validAIIdentifier(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && utf8.RuneCountInString(name) <= 64 &&
		!strings.ContainsAny(name, ".\x00\r\n")
}

func (p aiQueryPolicy) limits() (seconds, rows, bytes int) {
	seconds, rows, bytes = p.Timeout, p.MaxRows, p.MaxResultBytes
	if seconds == 0 {
		seconds = 20
	}
	if rows == 0 {
		rows = defaultQueryRows
	}
	if bytes == 0 {
		bytes = defaultQueryBytes
	}
	return
}

func (p aiQueryPolicy) allows(table string) bool {
	return p.Scope == "database" || slices.Contains(p.Tables, table)
}

var aiSQLParser = sqlparser.NewTestParser()

// Functions represented as generic calls can include stored routines and
// user-defined functions. Allow the built-ins used for ordinary analysis.
var aiSQLFunctions = strings.Fields(`
abs acos asin atan atan2 ceil ceiling floor exp ln log log10 log2 mod pi pow power round sign sqrt truncate
lower upper lcase ucase length char_length character_length octet_length concat concat_ws
reverse replace repeat lpad rpad left right substring substr substring_index locate instr trim ltrim rtrim
ascii strcmp format find_in_set coalesce if ifnull nullif greatest least
now current_date current_time current_timestamp curdate curtime utc_date utc_time utc_timestamp
date datediff date_format str_to_date date_add date_sub time hour minute second
day dayofmonth dayofweek dayofyear week weekofyear month monthname year yearweek quarter
timestamp timestampdiff timestampadd unix_timestamp from_unixtime last_day
json_extract json_unquote json_quote json_length json_type json_keys json_valid json_contains json_contains_path
json_object json_array
std stddev stddev_pop stddev_samp variance var_pop var_samp
`)

func validateAIQuery(connection MySQLConnection, query string, parameters int) error {
	if connection.AIQuery == nil {
		return errors.New("该连接尚未开放 AI 查询")
	}
	query = strings.TrimSpace(query)
	// Block executable MySQL comments and optimizer directives before parsing.
	if query == "" || len(query) > maxAISQL || strings.ContainsRune(query, 0) || strings.Contains(query, "/*") {
		return errors.New("请输入一条不含块注释的只读 SQL，长度最多 16 KiB")
	}
	stmt, binds, err := aiSQLParser.Parse2(query)
	if err != nil {
		return errors.New("无法解析 SQL，请使用一条 MySQL SELECT 查询")
	}
	if len(binds) != parameters {
		return errors.New("SQL 的 ? 占位符数量与绑定参数不符")
	}
	// Vitess represents SELECT without FROM as an implicit DUAL table.
	implicitDual := !strings.Contains(strings.ToLower(query), "dual")
	return walkAISelect(stmt, connection, nil, implicitDual)
}

func walkAISelect(stmt sqlparser.SQLNode, connection MySQLConnection, visible map[string]bool, implicitDual bool) error {
	var with *sqlparser.With
	switch q := stmt.(type) {
	case *sqlparser.Select:
		if q.Lock != sqlparser.NoLock || q.Into != nil || q.SQLCalcFoundRows {
			return errors.New("只读查询不允许锁表、SELECT INTO 或 SQL_CALC_FOUND_ROWS")
		}
		with = q.With
	case *sqlparser.Union:
		if q.Lock != sqlparser.NoLock || q.Into != nil {
			return errors.New("只读查询不允许锁表或 SELECT INTO")
		}
		with = q.With
	default:
		return errors.New("只支持 SELECT、UNION 和只读 WITH")
	}
	if with != nil {
		scope := make(map[string]bool, len(visible)+len(with.CTEs))
		for name := range visible {
			scope[name] = true
		}
		visible = scope
		for _, cte := range with.CTEs {
			name := cte.ID.String()
			if with.Recursive {
				visible[name] = true
			}
			if err := walkAISelect(cte.Subquery, connection, visible, implicitDual); err != nil {
				return err
			}
			visible[name] = true
		}
	}
	return sqlparser.Walk(func(node sqlparser.SQLNode) (bool, error) {
		switch n := node.(type) {
		case *sqlparser.With:
			return false, nil
		case *sqlparser.Select, *sqlparser.Union:
			if node != stmt {
				return false, walkAISelect(node, connection, visible, implicitDual)
			}
		case *sqlparser.AliasedTableExpr:
			if t, ok := n.Expr.(sqlparser.TableName); ok {
				name, database := t.Name.String(), t.Qualifier.String()
				if database == "" && (visible[name] || (implicitDual && name == "dual")) {
					return false, nil
				}
				if (database != "" && database != connection.Database) || !connection.AIQuery.allows(name) {
					return false, fmt.Errorf("表或视图 %q 未向 AI 开放", sqlparser.String(t))
				}
			}
		case *sqlparser.FuncExpr:
			if !n.Qualifier.IsEmpty() || !slices.Contains(aiSQLFunctions, n.Name.Lowered()) {
				return false, fmt.Errorf("只读查询不支持函数 %q", n.Name.String())
			}
		case *sqlparser.Argument:
			if !strings.HasPrefix(n.Name, "v") {
				return false, errors.New("SQL 参数请使用 ? 占位符")
			}
		case *sqlparser.Variable, *sqlparser.AssignmentExpr, *sqlparser.LockingFunc,
			*sqlparser.PerformanceSchemaFuncExpr, *sqlparser.Nextval:
			return false, errors.New("只读查询不允许访问会话变量、锁或序列")
		}
		return true, nil
	}, stmt)
}

func (c Catalog) aiConnection(name string) (MySQLConnection, error) {
	connection, found := c.mysql[name]
	if !found || connection.AIQuery == nil {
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
	if len(parameters) > 128 {
		return nil, errors.New("查询最多支持 128 个绑定参数")
	}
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
	seconds, rows, size := connection.AIQuery.limits()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	return executeMySQL(ctx, c.path, connection, query, args, rows, size, true)
}

func (c Catalog) describeAIQuery(ctx context.Context, connection MySQLConnection, table string, offset int) (any, error) {
	if table != "" && (!validAIIdentifier(table) || !connection.AIQuery.allows(table)) {
		return nil, errors.New("该表或视图未向 AI 开放")
	}
	if offset < 0 || offset > 1000000 {
		return nil, errors.New("元数据分页位置超出范围")
	}
	slot, err := c.aiQuerySlot(connection.Name)
	if err != nil {
		return nil, err
	}
	defer slot.Close()
	seconds, _, _ := connection.AIQuery.limits()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	db, err := connection.open(c.path, "", true)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, mysqlConnectionError(err)
	}
	defer tx.Rollback()
	const pageSize = 100
	query := "SELECT TABLE_NAME, COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_KEY, LEFT(COLUMN_COMMENT, 256) FROM information_schema.COLUMNS WHERE BINARY TABLE_SCHEMA = ?"
	args := []any{connection.Database}
	switch {
	case table != "":
		query += " AND BINARY TABLE_NAME = ?"
		args = append(args, table)
	case connection.AIQuery.Scope == "tables":
		tables := connection.AIQuery.Tables
		query += " AND BINARY TABLE_NAME IN (" + strings.Repeat("?,", len(tables)-1) + "?)"
		for _, name := range tables {
			args = append(args, name)
		}
	}
	query += " ORDER BY BINARY TABLE_NAME, ORDINAL_POSITION LIMIT " + strconv.Itoa(pageSize+1) + " OFFSET ?"
	args = append(args, offset)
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
	}{Database: connection.Database, Columns: make([]column, 0)}
	for rows.Next() {
		if len(result.Columns) == pageSize {
			result.NextOffset = offset + pageSize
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

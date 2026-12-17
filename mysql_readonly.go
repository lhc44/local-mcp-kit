package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

func checkCrossDatabaseSQL(ctx context.Context, conn *sql.Conn, query string) error {
	var mode string
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.sql_mode").Scan(&mode); err != nil {
		return fmt.Errorf("无法读取 MySQL 会话 SQL 模式: %w", err)
	}
	return validateMySQLReadEffects(query, mode)
}

// The transaction enforces table read-only access. Check independently for
// SELECT features that can touch the server's filesystem or take named locks.
func validateMySQLReadEffects(query, mode string) error {
	modes := strings.Split(mode, ",")
	noBackslash := slices.Contains(modes, "NO_BACKSLASH_ESCAPES")
	ansiQuotes := slices.Contains(modes, "ANSI_QUOTES")
	var functionName string
	for len(query) > 0 {
		switch {
		case query[0] <= ' ':
			query = query[1:]
		case query[0] == '#' || (strings.HasPrefix(query, "--") && len(query) > 2 && query[2] <= ' '):
			end := strings.IndexAny(query, "\r\n")
			if end == -1 {
				return nil
			}
			query = query[end:]
		case strings.HasPrefix(query, "/*"):
			if strings.HasPrefix(query, "/*!") || strings.HasPrefix(query, "/*M!") || strings.HasPrefix(query, "/*m!") {
				return errors.New("跨库只读查询不支持可执行 SQL 注释")
			}
			end := strings.Index(query[2:], "*/")
			if end == -1 {
				return errors.New("SQL 注释未闭合")
			}
			query = query[end+4:]
		case query[0] == '\'' || query[0] == '"' || query[0] == '`':
			identifier := query[0] == '`' || (query[0] == '"' && ansiQuotes)
			end := mysqlQuotedEnd(query, !identifier && !noBackslash)
			if end == -1 {
				return errors.New("SQL 引号未闭合")
			}
			functionName = ""
			if identifier {
				functionName = query[1 : end-1]
			}
			query = query[end:]
		case mysqlWordByte(query[0]):
			end := 1
			for end < len(query) && mysqlWordByte(query[end]) {
				end++
			}
			word := query[:end]
			if mysqlIntoKeyword(word) {
				return errors.New("跨库只读查询不允许 SELECT INTO")
			}
			functionName = word
			query = query[end:]
		default:
			if query[0] == '(' {
				switch strings.ToUpper(functionName) {
				case "LOAD_FILE", "GET_LOCK", "RELEASE_LOCK", "RELEASE_ALL_LOCKS",
					"SERVICE_GET_READ_LOCKS", "SERVICE_GET_WRITE_LOCKS", "SERVICE_RELEASE_LOCKS":
					return fmt.Errorf("跨库只读查询不允许调用 %s", functionName)
				}
			}
			functionName = ""
			query = query[1:]
		}
	}
	return nil
}

func mysqlQuotedEnd(query string, backslashEscapes bool) int {
	quote := query[0]
	for i := 1; i < len(query); i++ {
		switch {
		case backslashEscapes && query[i] == '\\':
			i++
		case query[i] == quote:
			if i+1 < len(query) && query[i+1] == quote {
				i++
			} else {
				return i + 1
			}
		}
	}
	return -1
}

func mysqlWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$'
}

func mysqlIntoKeyword(word string) bool {
	start := len(word) - len("INTO")
	if start < 0 || !strings.EqualFold(word[start:], "INTO") {
		return false
	}
	// A numeric literal may end immediately before INTO.
	return start == 0 || (word[start-1] >= '0' && word[start-1] <= '9') ||
		(start > 2 && strings.EqualFold(word[:2], "0x"))
}

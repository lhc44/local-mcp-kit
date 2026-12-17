package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	maxQueryDrafts   = 16
	maxQueryVersions = 24
)

type queryToolSpec struct {
	Name        string               `json:"name"`
	Connection  string               `json:"connection"`
	Description string               `json:"description"`
	Inputs      map[string]Parameter `json:"inputs,omitempty"`
	SQL         string               `json:"sql"`
	Bind        []string             `json:"bind,omitempty"`
}

type queryDraft struct {
	Tool         queryToolSpec `json:"tool"`
	BaseRevision string        `json:"baseRevision,omitempty"`
	Updated      time.Time     `json:"updated"`
	Test         *queryTrial   `json:"test,omitempty"`
}

type queryTrial struct {
	ConnectionRevision string        `json:"connectionRevision"`
	Columns            []queryColumn `json:"columns"`
	RowCount           int           `json:"rowCount"`
}

type queryVersion struct {
	ID       string    `json:"id"`
	Tool     Tool      `json:"tool"`
	Replaced time.Time `json:"replaced"`
}

type queryToolRevision struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

func valueRevision(value any) string {
	raw, _ := json.Marshal(value)
	id := sha256.Sum256(raw)
	return hex.EncodeToString(id[:])
}

func (spec queryToolSpec) tool() Tool {
	return Tool{Name: spec.Name, Connection: spec.Connection, Description: spec.Description, Inputs: spec.Inputs,
		SQL: spec.SQL, Bind: spec.Bind, Kind: "mysql"}
}

func (spec queryToolSpec) validate(connection MySQLConnection) error {
	if err := validateEntry(spec.Name, spec.Description, spec.Inputs, make(map[string]bool)); err != nil {
		return err
	}
	if _, reserved := aiMCPTools[spec.Name]; reserved {
		return errors.New("该名称已被 AI 查询入口使用")
	}
	if err := spec.tool().validateMySQL(); err != nil {
		return err
	}
	return validateAIQuery(connection, spec.SQL, len(spec.Bind))
}

func (c Catalog) runManagedQuery(ctx context.Context, tool Tool, args map[string]json.RawMessage) Result {
	connection, err := c.aiConnection(tool.Connection)
	if err != nil {
		return failure(err)
	}
	bound, err := mysqlToolArguments(tool, args)
	if err != nil {
		return failure(err)
	}
	result := c.executeAIQuery(ctx, connection, tool.SQL, bound)
	if result.Error == "" && !slices.Equal(result.queryColumns, tool.AIColumns) {
		return failure(errors.New("返回字段或类型已变化，请试跑并重新确认发布"))
	}
	return result
}

func (c Catalog) getQueryDraft(name, revision string) (queryDraft, error) {
	draft, found := c.config.AIDrafts[name]
	if !found {
		return queryDraft{}, errors.New("未找到该查询草稿")
	}
	if revision == "" || valueRevision(draft) != revision {
		return queryDraft{}, errors.New("草稿已变化，请重新读取当前版本")
	}
	return draft, nil
}

func (c Catalog) queryToolState(name string) (any, error) {
	if name != "" {
		draft, hasDraft := c.config.AIDrafts[name]
		tool, hasTool := c.tools[name]
		if hasTool {
			_, err := c.aiConnection(tool.Connection)
			hasTool = tool.Kind == "mysql" && !tool.LocalOnly && err == nil
		}
		if hasDraft {
			_, err := c.aiConnection(draft.Tool.Connection)
			hasDraft = err == nil
		}
		if !hasTool && !hasDraft {
			return nil, errors.New("未找到已授权的查询工具或草稿")
		}
		result := make(map[string]any)
		if hasDraft {
			result["draft"], result["draft_revision"] = draft, valueRevision(draft)
		}
		if hasTool {
			spec := queryToolSpec{tool.Name, tool.Connection, tool.Description, tool.Inputs, tool.SQL, tool.Bind}
			result["tool"], result["tool_revision"], result["ai_managed"] = spec, valueRevision(tool), tool.AIColumns != nil
		}
		return result, nil
	}
	type entry struct {
		Name       string `json:"name"`
		Connection string `json:"connection"`
		Revision   string `json:"revision"`
		AIManaged  bool   `json:"ai_managed,omitempty"`
	}
	drafts, tools := make([]entry, 0), make([]entry, 0)
	for _, draft := range c.config.AIDrafts {
		if _, err := c.aiConnection(draft.Tool.Connection); err == nil {
			drafts = append(drafts, entry{Name: draft.Tool.Name, Connection: draft.Tool.Connection, Revision: valueRevision(draft)})
		}
	}
	for _, tool := range c.config.Tools {
		if _, err := c.aiConnection(tool.Connection); tool.Kind == "mysql" && !tool.LocalOnly && err == nil {
			tools = append(tools, entry{Name: tool.Name, Connection: tool.Connection, Revision: valueRevision(tool), AIManaged: tool.AIColumns != nil})
		}
	}
	slices.SortFunc(drafts, func(a, b entry) int { return strings.Compare(a.Name, b.Name) })
	return map[string]any{"drafts": drafts, "tools": tools}, nil
}

func saveAIQueryDraft(ctx context.Context, path string, spec queryToolSpec, draftRevision, toolRevision string) (queryToolRevision, error) {
	var result queryToolRevision
	err := modify(path, false, func(cfg *Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		catalog := newCatalog(*cfg, path)
		connection, err := catalog.aiConnection(spec.Connection)
		if err != nil {
			return err
		}
		if err := spec.validate(connection); err != nil {
			return err
		}
		if _, exists := catalog.flows[spec.Name]; exists {
			return errors.New("该名称已被工作流使用")
		}
		base, exists := catalog.tools[spec.Name]
		if exists {
			if base.Kind != "mysql" || base.LocalOnly || base.Connection != spec.Connection {
				return errors.New("只能编辑相同连接上的 MySQL 查询工具")
			}
			if toolRevision != valueRevision(base) {
				return errors.New("工具已变化，请先读取当前版本")
			}
		} else if toolRevision != "" {
			return errors.New("原工具已移除，请刷新工具列表")
		}
		if draft, found := cfg.AIDrafts[spec.Name]; found {
			if draftRevision != valueRevision(draft) {
				return errors.New("同名草稿已存在或已修改，请先读取当前草稿")
			}
		} else if draftRevision != "" {
			return errors.New("草稿已移除，请刷新工具列表")
		} else if len(cfg.AIDrafts) >= maxQueryDrafts {
			return errors.New("查询草稿数量已达上限，请先发布或删除旧草稿")
		}
		if cfg.AIDrafts == nil {
			cfg.AIDrafts = make(map[string]queryDraft)
		}
		draft := queryDraft{Tool: spec, BaseRevision: toolRevision, Updated: time.Now().UTC()}
		cfg.AIDrafts[spec.Name] = draft
		result = queryToolRevision{Name: spec.Name, Revision: valueRevision(draft)}
		return nil
	})
	return result, err
}

func (c Catalog) testAIQueryDraft(ctx context.Context, name, revision string, args map[string]json.RawMessage) (Result, queryToolRevision, error) {
	draft, err := c.getQueryDraft(name, revision)
	if err != nil {
		return Result{}, queryToolRevision{}, err
	}
	connection, err := c.aiConnection(draft.Tool.Connection)
	if err != nil {
		return Result{}, queryToolRevision{}, err
	}
	bound, err := mysqlToolArguments(draft.Tool.tool(), args)
	if err != nil {
		return Result{}, queryToolRevision{}, err
	}
	result := c.executeAIQuery(ctx, connection, draft.Tool.SQL, bound)
	if result.Error != "" {
		return Result{}, queryToolRevision{}, errors.New(result.Error)
	}
	var saved queryToolRevision
	err = modify(c.path, false, func(cfg *Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current := newCatalog(*cfg, c.path)
		currentConnection, err := current.aiConnection(connection.Name)
		if err != nil || valueRevision(currentConnection) != valueRevision(connection) {
			return errors.New("试跑期间连接配置已变化，请重新试跑")
		}
		tested, err := current.getQueryDraft(name, revision)
		if err != nil {
			return err
		}
		tested.Test = &queryTrial{ConnectionRevision: valueRevision(connection), Columns: result.queryColumns, RowCount: *result.rowCount}
		cfg.AIDrafts[name] = tested
		saved = queryToolRevision{Name: name, Revision: valueRevision(tested)}
		return nil
	})
	return result, saved, err
}

func publishAIQueryDraft(ctx context.Context, path, name, revision string, approved bool) (queryToolRevision, error) {
	var result queryToolRevision
	err := modify(path, false, func(cfg *Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		catalog := newCatalog(*cfg, path)
		draft, err := catalog.getQueryDraft(name, revision)
		if err != nil {
			return err
		}
		connection, err := catalog.aiConnection(draft.Tool.Connection)
		if err != nil {
			return err
		}
		if err := draft.Tool.validate(connection); err != nil {
			return err
		}
		if draft.Test == nil || len(draft.Test.Columns) == 0 || draft.Test.ConnectionRevision != valueRevision(connection) {
			return errors.New("请用当前连接配置成功试跑该草稿后再发布")
		}
		if !approved && connection.AIQuery.Publishing != "auto" {
			return errors.New("该连接需要在工作台确认发布")
		}
		if _, exists := catalog.flows[name]; exists {
			return errors.New("同名工作流已存在")
		}
		tool := draft.Tool.tool()
		tool.AIColumns = draft.Test.Columns
		position := slices.IndexFunc(cfg.Tools, func(t Tool) bool { return t.Name == name })
		if position >= 0 {
			old := cfg.Tools[position]
			if draft.BaseRevision != valueRevision(old) {
				return errors.New("已发布工具在草稿创建后发生变化，请重新读取和试跑")
			}
			if !approved && (old.AIColumns == nil || old.Connection != tool.Connection ||
				!sameInputContract(old.Inputs, tool.Inputs) || !slices.Equal(old.AIColumns, tool.AIColumns)) {
				return errors.New("此更改涉及已有工具、输入参数或返回字段，请在工作台确认发布")
			}
			tool.EntryOptions, tool.Resources = old.EntryOptions, old.Resources
			tool.SaveDetails = false
			cfg.rememberQueryVersion(old)
			cfg.Tools[position] = tool
		} else {
			if draft.BaseRevision != "" {
				return errors.New("原工具已移除，请重新创建草稿")
			}
			cfg.Tools = append(cfg.Tools, tool)
		}
		delete(cfg.AIDrafts, name)
		result = queryToolRevision{Name: name, Revision: valueRevision(tool)}
		return nil
	})
	return result, err
}

func sameInputContract(a, b map[string]Parameter) bool {
	if len(a) != len(b) {
		return false
	}
	for name, param := range a {
		other, found := b[name]
		if !found || param.Type != other.Type || param.Optional != other.Optional ||
			string(param.Default) != string(other.Default) {
			return false
		}
	}
	return true
}

func (cfg *Config) rememberQueryVersion(tool Tool) {
	previous := queryVersion{Tool: tool, Replaced: time.Now().UTC()}
	previous.ID = valueRevision(previous)
	cfg.AIQueryVersions = append([]queryVersion{previous}, cfg.AIQueryVersions...)
	cfg.AIQueryVersions = cfg.AIQueryVersions[:min(len(cfg.AIQueryVersions), maxQueryVersions)]
}

func rollbackAIQueryTool(path, name, expectedRevision, versionID string) error {
	return modify(path, false, func(cfg *Config) error {
		position := slices.IndexFunc(cfg.Tools, func(tool Tool) bool { return tool.Name == name })
		if position < 0 || cfg.Tools[position].Kind != "mysql" || valueRevision(cfg.Tools[position]) != expectedRevision {
			return errors.New("当前工具已发生变化，请刷新后再回滚")
		}
		index := slices.IndexFunc(cfg.AIQueryVersions, func(version queryVersion) bool {
			return version.Tool.Name == name && version.ID == versionID
		})
		if index < 0 {
			return errors.New("未找到该历史版本")
		}
		target := cfg.AIQueryVersions[index].Tool
		catalog := newCatalog(*cfg, path)
		connection, err := catalog.aiConnection(target.Connection)
		if err != nil {
			return err
		}
		if err := validateAIQuery(connection, target.SQL, len(target.Bind)); err != nil {
			return fmt.Errorf("历史版本不符合当前授权: %w", err)
		}
		if target.AIColumns == nil {
			// A legacy version may have been manually managed before adoption.
			// Retest it before restoring it under the current AI policy.
			return errors.New("该历史版本没有试跑记录，请将旧 SQL 保存为草稿并试跑后发布")
		}
		cfg.rememberQueryVersion(cfg.Tools[position])
		cfg.Tools[position] = target
		return nil
	})
}

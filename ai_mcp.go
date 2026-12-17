package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
)

var aiMCPTools = map[string]toolDefinition{
	"describe_database": aiDefinition("describe_database", "列出已开放的 MySQL 连接，或分页查看库、表和字段。连接的 cross_database 为 true 时可以浏览其他数据库。",
		map[string]parameterSchema{
			"connection":     {Type: "string", Description: "省略时列出可用连接"},
			"database":       {Type: "string", Description: "查看指定库的结构，省略时使用连接的默认库"},
			"table":          {Type: "string", Description: "可选表名或视图名"},
			"list_databases": {Type: "boolean", Description: "跨库模式下设为 true 可列出可见数据库，同时省略 database 和 table"},
			"offset":         {Type: "integer", Description: "上页返回的 next_offset"},
		}),
	"query_readonly": aiDefinition("query_readonly", "在已开放的 MySQL 连接执行一条 SELECT。使用 ? 绑定参数。跨库模式可用 库名.表名 查询或关联授权的数据。",
		map[string]parameterSchema{
			"connection": {Type: "string", Description: "describe_database 返回的连接名"},
			"sql":        {Type: "string", Description: "单条只读 SQL"},
			"parameters": {Type: "array", Description: "按 ? 的顺序传入字符串、数字、布尔值或 null"},
		}, "connection", "sql"),
	"list_query_tools": aiDefinition("list_query_tools", "列出可编辑的 MySQL 查询和 AI 草稿。填写 name 可读取工具定义以及后续编辑所需的版本。",
		map[string]parameterSchema{"name": {Type: "string", Description: "查询工具调用名"}}),
	"save_query_tool": aiDefinition("save_query_tool", "创建或更新 MySQL 查询草稿。编辑已发布工具传入其 tool_revision，修改已有草稿还要传入 draft_revision。",
		map[string]parameterSchema{
			"tool": {Type: "object", Properties: map[string]parameterSchema{
				"name":        {Type: "string", Description: "工具调用名"},
				"connection":  {Type: "string", Description: "已开放的 MySQL 连接名"},
				"description": {Type: "string", Description: "工具用途"},
				"sql":         {Type: "string", Description: "单条只读 SQL，变量使用 ?"},
				"inputs":      {Type: "object", Description: "入参名映射至定义，例如 {\"user_id\":{\"type\":\"integer\",\"description\":\"用户编号\"}}。type 支持 string、integer、number、boolean，optional 和 default 可选"},
				"bind":        {Type: "array", Description: "按 ? 的顺序填写入参名", Items: &parameterSchema{Type: "string"}},
			}, Required: []string{"name", "connection", "description", "sql"}},
			"draft_revision": {Type: "string", Description: "现有草稿版本"},
			"tool_revision":  {Type: "string", Description: "被修改工具的当前版本"},
		}, "tool"),
	"test_query_tool": aiDefinition("test_query_tool", "试跑指定版本的草稿，返回查询结果和发布时应使用的新版本。",
		map[string]parameterSchema{
			"name":      {Type: "string", Description: "查询工具调用名"},
			"revision":  {Type: "string", Description: "当前草稿版本"},
			"arguments": {Type: "object", Description: "按草稿 inputs 提供试跑参数"},
		}, "name", "revision"),
	"publish_query_tool": aiDefinition("publish_query_tool", "发布已成功试跑的草稿。改动已发布工具的参数或返回字段需要工作台确认。",
		map[string]parameterSchema{
			"name":     {Type: "string", Description: "查询工具调用名"},
			"revision": {Type: "string", Description: "试跑后返回的新草稿版本"},
		}, "name", "revision"),
}

func aiDefinition(name, description string, props map[string]parameterSchema, required ...string) toolDefinition {
	return toolDefinition{Name: name, Description: description,
		InputSchema: jsonSchema{Type: "object", Properties: props, Required: required}}
}

func (cfg Config) aiQueriesEnabled() bool {
	return slices.ContainsFunc(cfg.MySQL, func(connection MySQLConnection) bool { return connection.AIReadOnly })
}

func (c Catalog) callAITool(ctx context.Context, name string, args map[string]json.RawMessage) Result {
	raw, err := json.Marshal(args)
	if err != nil {
		return failure(err)
	}
	data, result, err := c.dispatchAIQuery(ctx, name, raw)
	if err != nil {
		return failure(err)
	}
	if data == nil {
		return result
	}
	out, err := json.Marshal(data)
	if err != nil {
		return failure(err)
	}
	return Result{Stdout: string(out), ExitCode: 0, workflowOutput: true, rowCount: result.rowCount}
}

func (c Catalog) dispatchAIQuery(ctx context.Context, name string, args []byte) (any, Result, error) {
	switch name {
	case "describe_database":
		var input aiDatabaseDescription
		if err := strictJSON(args, &input); err != nil {
			return nil, Result{}, err
		}
		if input.Connection == "" {
			if input.ListDatabases || input.Database != "" || input.Table != "" || input.Offset != 0 {
				return nil, Result{}, errors.New("查看数据库、表结构或分页需要连接名称")
			}
			type source struct {
				Name          string `json:"name"`
				Database      string `json:"database"`
				CrossDatabase bool   `json:"cross_database,omitempty"`
			}
			connections := make([]source, 0)
			for _, connection := range c.config.MySQL {
				if connection.AIReadOnly {
					connections = append(connections, source{connection.Name, connection.Database, connection.AICrossDatabase})
				}
			}
			return map[string]any{"connections": connections}, Result{}, nil
		}
		connection, err := c.aiConnection(input.Connection)
		if err != nil {
			return nil, Result{}, err
		}
		data, err := c.describeAIQuery(ctx, connection, input)
		return data, Result{}, err
	case "query_readonly":
		var input struct {
			Connection string            `json:"connection"`
			SQL        string            `json:"sql"`
			Parameters []json.RawMessage `json:"parameters"`
		}
		if err := strictJSON(args, &input); err != nil {
			return nil, Result{}, err
		}
		connection, err := c.aiConnection(input.Connection)
		if err != nil {
			return nil, Result{}, err
		}
		bound, err := aiQueryArguments(input.Parameters)
		if err != nil {
			return nil, Result{}, err
		}
		return nil, c.executeAIQuery(ctx, connection, input.SQL, bound), nil
	case "list_query_tools":
		var input struct {
			Name string `json:"name"`
		}
		if err := strictJSON(args, &input); err != nil {
			return nil, Result{}, err
		}
		data, err := c.queryToolState(input.Name)
		return data, Result{}, err
	case "save_query_tool":
		var input struct {
			Tool          queryToolSpec `json:"tool"`
			DraftRevision string        `json:"draft_revision"`
			ToolRevision  string        `json:"tool_revision"`
		}
		if err := strictJSON(args, &input); err != nil {
			return nil, Result{}, err
		}
		data, err := saveAIQueryDraft(ctx, c.path, input.Tool, input.DraftRevision, input.ToolRevision)
		return data, Result{}, err
	case "test_query_tool":
		var input struct {
			Name      string                     `json:"name"`
			Revision  string                     `json:"revision"`
			Arguments map[string]json.RawMessage `json:"arguments"`
		}
		if err := strictJSON(args, &input); err != nil {
			return nil, Result{}, err
		}
		result, tested, err := c.testAIQueryDraft(ctx, input.Name, input.Revision, input.Arguments)
		if err != nil {
			return nil, Result{}, err
		}
		query, err := mcpToolText(result)
		return map[string]any{"name": tested.Name, "revision": tested.Revision, "result": json.RawMessage(query),
			"columns": result.queryColumns}, result, err
	case "publish_query_tool":
		var input queryToolRevision
		if err := strictJSON(args, &input); err != nil {
			return nil, Result{}, err
		}
		data, err := publishAIQueryDraft(ctx, c.path, input.Name, input.Revision, false)
		return data, Result{}, err
	default:
		return nil, Result{}, errors.New("未知 AI 查询命令")
	}
}

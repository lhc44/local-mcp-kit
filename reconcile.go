package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const fixtureOrders = "order_id,amount_cents\n1001,1599\n1002,2099\n1003,900\n"
const fixtureLedger = `{"rows":[{"order_id":"1001","amount_cents":1599},{"order_id":"1002","amount_cents":1999}]}`

type statementOrder struct {
	ID     string `json:"order_id"`
	Amount int64  `json:"amount_cents"`
}

func readOrderStatement(text string) ([]statementOrder, error) {
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\uFEFF")))
	reader.FieldsPerRecord = 2
	header, err := reader.Read()
	if err != nil || header[0] != "order_id" || header[1] != "amount_cents" {
		return nil, errors.New("expected CSV header order_id,amount_cents")
	}
	orders := []statementOrder{}
	seen := map[string]bool{}
	for line := 2; ; line++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		id := strings.TrimSpace(row[0])
		amount, err := strconv.ParseInt(strings.TrimSpace(row[1]), 10, 64)
		if err != nil || amount < 0 || id == "" || len(id) > 128 || seen[id] {
			return nil, fmt.Errorf("CSV row %d has an invalid amount, missing ID or duplicate order", line)
		}
		if len(orders) == maxLoopItems {
			return nil, fmt.Errorf("CSV supports up to %d orders per run", maxLoopItems)
		}
		seen[id] = true
		orders = append(orders, statementOrder{ID: id, Amount: amount})
	}
	if len(orders) == 0 {
		return nil, errors.New("statement is empty")
	}
	return orders, nil
}

func reconcileReport(text string, checks string, out io.Writer) error {
	orders, err := readOrderStatement(text)
	if err != nil {
		return err
	}
	var results []struct {
		JSON json.RawMessage `json:"json"`
	}
	if err := json.Unmarshal([]byte(checks), &results); err != nil {
		return err
	}
	if len(results) != len(orders) {
		return errors.New("expected one ledger result for each statement order")
	}
	type difference struct {
		ID        string `json:"order_id"`
		Status    string `json:"status"`
		Statement int64  `json:"statement_cents"`
		Ledger    *int64 `json:"ledger_cents,omitempty"`
	}
	report := struct {
		Checked     int          `json:"checked"`
		Matched     int          `json:"matched"`
		Differences []difference `json:"differences"`
	}{Checked: len(orders), Differences: []difference{}}
	for i, order := range orders {
		var ledger struct {
			Rows []struct {
				Amount json.RawMessage `json:"amount_cents"`
			} `json:"rows"`
		}
		if err := json.Unmarshal(results[i].JSON, &ledger); err != nil || ledger.Rows == nil || len(ledger.Rows) > 1 {
			return fmt.Errorf("ledger query for order %q must return zero or one row", order.ID)
		}
		diff := difference{ID: order.ID, Statement: order.Amount, Status: "missing"}
		if len(ledger.Rows) == 1 {
			raw := ledger.Rows[0].Amount
			// CAST to CHAR or an integer SQL column can both be used as the source.
			var quoted string
			if json.Unmarshal(raw, &quoted) == nil {
				raw = json.RawMessage(quoted)
			}
			value, err := parameterText(raw, "integer")
			if err != nil {
				return fmt.Errorf("ledger amount for order %q must be an integer: %w", order.ID, err)
			}
			amount, _ := strconv.ParseInt(value, 10, 64)
			if amount == order.Amount {
				report.Matched++
				continue
			}
			diff.Status, diff.Ledger = "amount_mismatch", &amount
		}
		report.Differences = append(report.Differences, diff)
	}
	return writeJSON(out, report, false)
}

func runReconcileDemo(args []string, text string, out io.Writer) error {
	switch args[0] {
	case "statement":
		if len(args) != 1 {
			break
		}
		orders, err := readOrderStatement(text)
		if err != nil {
			return err
		}
		return writeJSON(out, orders, false)
	case "fixture-ledger":
		if len(args) != 2 {
			break
		}
		var fixture struct {
			Rows []statementOrder `json:"rows"`
		}
		if err := json.Unmarshal([]byte(fixtureLedger), &fixture); err != nil {
			return err
		}
		rows := []statementOrder{}
		for _, order := range fixture.Rows {
			if order.ID == args[1] {
				rows = append(rows, order)
			}
		}
		return writeJSON(out, map[string][]statementOrder{"rows": rows}, false)
	case "reconcile":
		if len(args) != 1 {
			break
		}
		checks, statement, ok := strings.Cut(text, "\n")
		if !ok {
			return errors.New("expected ledger results and a CSV statement")
		}
		return reconcileReport(statement, checks, out)
	}
	return errors.New("invalid reconciliation demo operation or arguments")
}

func orderPack(mysql bool) WorkflowPack {
	const group = "订单对账"
	opts := EntryOptions{Group: group, Tags: []string{"对账", "订单"}, LocalOnly: true}
	statement := Tool{EntryOptions: opts, Name: "reconcile_read_statement", Kind: "cli", Target: kitExecutable,
		Description: "读取 CSV 对账单", Inputs: map[string]Parameter{"statement": {Type: "string"}},
		Args: []string{"demo", "statement"}, Stdin: "{{input.statement}}"}
	lookup := Tool{EntryOptions: opts, Name: "reconcile_fixture_lookup", Kind: "cli", Target: kitExecutable,
		Description: "从离线账本读取订单金额", Inputs: map[string]Parameter{"order_id": {Type: "string"}},
		Args: []string{"demo", "fixture-ledger", "{{input.order_id}}"}}
	report := Tool{EntryOptions: opts, Name: "reconcile_build_report", Kind: "cli", Target: kitExecutable,
		Description: "生成订单差异报告", Inputs: map[string]Parameter{"statement": {Type: "string"}, "ledger_results": {Type: "string"}},
		Args: []string{"demo", "reconcile"}, Stdin: "{{input.ledger_results}}\n{{input.statement}}"}
	name := "order_reconcile_demo"
	if mysql {
		name = "order_reconcile_mysql"
		lookup = Tool{EntryOptions: opts, Name: "reconcile_mysql_lookup", Kind: "mysql", Connection: "orders",
			Description: "按订单号读取数据库中的金额", Inputs: lookup.Inputs,
			SQL: "SELECT amount_cents FROM orders WHERE order_id = ? LIMIT 2", Bind: []string{"order_id"}}
	}
	fromStatement := json.RawMessage(`{"input":"statement"}`)
	flow := Flow{
		EntryOptions: EntryOptions{Group: group, Tags: []string{"对账", "订单"}},
		Name:         name, Description: "校验 CSV 对账单并输出金额差异和缺失订单",
		Inputs:    map[string]Parameter{"statement": {Type: "string", Description: "含 order_id,amount_cents 表头的 CSV"}},
		Example:   map[string]json.RawMessage{"statement": json.RawMessage(strconv.Quote(fixtureOrders))},
		Resources: []string{"reconcile_csv_format"},
		Steps: []Step{
			{ID: "parse_statement", Tool: statement.Name, With: map[string]json.RawMessage{"statement": fromStatement}},
			{ID: "read_ledger", Tool: lookup.Name, Loop: &Loop{Input: "order_id", Items: json.RawMessage(`{"step":"parse_statement","output":"json"}`), ItemPointer: "/order_id"}},
			{ID: "build_report", Tool: report.Name, With: map[string]json.RawMessage{
				"statement": fromStatement, "ledger_results": json.RawMessage(`{"step":"read_ledger","output":"stdout"}`),
			}},
		},
	}
	cfg := emptyConfig()
	cfg.Tools, cfg.Flows = []Tool{statement, lookup, report}, []Flow{flow}
	cfg.Resources = []Resource{{Name: "reconcile_csv_format", Description: "订单对账单字段与示例", MIMEType: "text/plain",
		Text: "第一行是 order_id,amount_cents。金额使用整数分，每个订单号只出现一次。每批最多 50 条。\n\n" + fixtureOrders}}
	cfg.Prompts = []Prompt{{Name: name, Description: "核对订单差异", Tool: name,
		Inputs: map[string]string{"statement": "CSV 对账单全文"}, Template: "使用关联工具核对对账单，汇总金额差异及缺失订单。\n\n{{input.statement}}"}}
	return WorkflowPack{Format: 1, Catalog: cfg}
}

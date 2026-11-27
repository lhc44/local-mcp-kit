package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const maxLoopItems = 50

type Loop struct {
	Items       json.RawMessage `json:"items"`
	Input       string          `json:"input"`
	ItemPointer string          `json:"itemPointer,omitempty"`
}

func (loop Loop) validate(tool Tool, bindings map[string]json.RawMessage, scope bindingScope) error {
	param, ok := tool.Inputs[loop.Input]
	if !ok {
		return fmt.Errorf("choose a tool parameter for each item: %q", loop.Input)
	}
	if _, ok := bindings[loop.Input]; ok {
		return fmt.Errorf("input %q is already supplied by the loop", loop.Input)
	}
	if loop.ItemPointer != "" && !strings.HasPrefix(loop.ItemPointer, "/") {
		return errors.New("itemPointer must be a JSON Pointer starting with /")
	}
	raw := bytes.TrimSpace(loop.Items)
	if len(raw) > 0 && raw[0] == '{' {
		if err := scope.validate(raw, "string"); err != nil {
			return err
		}
		var ref Reference
		if err := json.Unmarshal(raw, &ref); err != nil {
			return err
		}
		if ref.Input == "" && ref.Variable == "" && ref.Output != "json" {
			return errors.New("loop items require JSON output or a text workflow input containing a JSON array")
		}
		return nil
	}
	_, err := loop.values(raw, param.Type)
	return err
}

// Resolve and check all item bindings before starting any subprocess.
func (loop Loop) values(raw json.RawMessage, kind string) ([]json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, errors.New("loop items must be a JSON array")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	if len(items) > maxLoopItems {
		return nil, fmt.Errorf("loop items exceed the limit of %d", maxLoopItems)
	}
	for i, item := range items {
		if loop.ItemPointer != "" {
			value, err := jsonAtPointer(item, loop.ItemPointer)
			if err != nil {
				return nil, fmt.Errorf("loop item %d: %w", i+1, err)
			}
			item = value
		}
		if _, err := parameterText(item, kind); err != nil {
			return nil, fmt.Errorf("loop item %d: %w", i+1, err)
		}
		items[i] = item
	}
	return items, nil
}

func (loop Loop) run(ctx context.Context, catalog Catalog, tool Tool, values flowValues, bound map[string]json.RawMessage, trace *StepTrace) Result {
	source := bytes.TrimSpace(loop.Items)
	raw, err := values.resolve(source)
	if err != nil {
		return failure(fmt.Errorf("loop items: %w", err))
	}
	if len(source) > 0 && source[0] == '{' {
		var ref Reference
		if err := json.Unmarshal(source, &ref); err != nil {
			return failure(err)
		}
		if ref.Input != "" || ref.Variable != "" {
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return failure(fmt.Errorf("loop items input: %w", err))
			}
			raw = json.RawMessage(value)
		}
	}
	items, err := loop.values(raw, tool.Inputs[loop.Input].Type)
	if err != nil {
		return failure(err)
	}
	if trace != nil {
		trace.Input = traceJSON(map[string]any{"parameters": bound, "items": items, "input": loop.Input})
		trace.Reason = fmt.Sprintf("%d items", len(items))
	}
	var output bytes.Buffer
	output.WriteString("[")
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return failure(err)
		}
		bound[loop.Input] = item
		result := catalog.runTool(ctx, tool, bound)
		if result.Error != "" {
			result.Error = fmt.Sprintf("loop item %d of %d: %s", i+1, len(items), result.Error)
			return result
		}
		var value json.RawMessage
		stdout := strings.TrimSpace(strings.TrimPrefix(result.Stdout, "\uFEFF"))
		if json.Valid([]byte(stdout)) {
			value = json.RawMessage(stdout)
		}
		entry, err := json.Marshal(struct {
			Stdout string          `json:"stdout"`
			Stderr string          `json:"stderr,omitempty"`
			JSON   json.RawMessage `json:"json,omitempty"`
		}{Stdout: result.Stdout, Stderr: result.Stderr, JSON: value})
		if err != nil {
			return failure(err)
		}
		if result.Truncated || output.Len()+len(entry)+2 > maxOutput {
			return failure(fmt.Errorf("loop output exceeds %d bytes at item %d", maxOutput, i+1))
		}
		if i > 0 {
			output.WriteByte(',')
		}
		output.Write(entry)
	}
	output.WriteByte(']')
	return Result{Stdout: output.String()}
}

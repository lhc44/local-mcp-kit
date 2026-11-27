package main

import (
	"encoding/json"
	"fmt"
)

type Assignment struct {
	Variable string          `json:"variable"`
	Value    json.RawMessage `json:"value"`
}

func defaultVariable(kind string) json.RawMessage {
	switch kind {
	case "string":
		return json.RawMessage(`""`)
	case "boolean":
		return json.RawMessage("false")
	default:
		return json.RawMessage("0")
	}
}

func (assignment Assignment) validate(scope bindingScope) error {
	variable, ok := scope.variables[assignment.Variable]
	if !ok {
		return fmt.Errorf("unknown workflow variable %q", assignment.Variable)
	}
	return scope.validate(assignment.Value, variable.Type)
}

func (assignment Assignment) run(values flowValues, kind string) Result {
	value, err := values.resolve(assignment.Value)
	if err != nil {
		return failure(fmt.Errorf("set variable %s: %w", assignment.Variable, err))
	}
	if _, err := parameterText(value, kind); err != nil {
		return failure(fmt.Errorf("set variable %s: %w", assignment.Variable, err))
	}
	if len(value) > maxOutput {
		return failure(fmt.Errorf("variable %s exceeds %d bytes", assignment.Variable, maxOutput))
	}
	values.variables[assignment.Variable] = value
	return Result{Stdout: string(value)}
}

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

type Condition struct {
	Type   string          `json:"type"`
	Left   json.RawMessage `json:"left"`
	Op     string          `json:"op"`
	Right  json.RawMessage `json:"right"`
	Assert bool            `json:"assert,omitempty"`
}

type Gate struct {
	Step string `json:"step"`
	Pass bool   `json:"pass"`
}

func (c Condition) validate(inputs map[string]Parameter, seen map[string]bool) error {
	if !slices.Contains([]string{"string", "integer", "number", "boolean"}, c.Type) {
		return errors.New("invalid comparison type")
	}
	if c.Op != "eq" && c.Op != "ne" &&
		((c.Type != "integer" && c.Type != "number") || !slices.Contains([]string{"gt", "ge", "lt", "le"}, c.Op)) {
		return errors.New("invalid operator for the comparison type")
	}
	if err := validateBinding(c.Left, c.Type, inputs, seen); err != nil {
		return fmt.Errorf("left operand: %w", err)
	}
	if err := validateBinding(c.Right, c.Type, inputs, seen); err != nil {
		return fmt.Errorf("right operand: %w", err)
	}
	return nil
}

func (c Condition) run(inputs map[string]json.RawMessage, outputs map[string]Result) (Result, bool) {
	left, err := conditionValue(c.Left, c.Type, inputs, outputs)
	if err != nil {
		return failure(fmt.Errorf("left operand: %w", err)), false
	}
	right, err := conditionValue(c.Right, c.Type, inputs, outputs)
	if err != nil {
		return failure(fmt.Errorf("right operand: %w", err)), false
	}
	order := strings.Compare(left, right)
	if c.Type == "integer" || c.Type == "number" {
		a, aOK := boundedDecimal(left)
		b, bOK := boundedDecimal(right)
		if !aOK || !bOK {
			return failure(errors.New("comparison number is out of range")), false
		}
		order = a.Cmp(b)
	}
	var passed bool
	switch c.Op {
	case "eq":
		passed = order == 0
	case "ne":
		passed = order != 0
	case "gt":
		passed = order > 0
	case "ge":
		passed = order >= 0
	case "lt":
		passed = order < 0
	case "le":
		passed = order <= 0
	}
	result := Result{Stdout: fmt.Sprintf(`{"pass":%t}`, passed)}
	if c.Assert && !passed {
		result.ExitCode, result.Error = 1, "condition was false"
	}
	return result, passed
}

func conditionValue(raw json.RawMessage, kind string, inputs map[string]json.RawMessage, outputs map[string]Result) (string, error) {
	value, err := bindArgument(raw, inputs, outputs)
	if err != nil {
		return "", err
	}
	return parameterText(value, kind)
}

func boundedDecimal(value string) (*big.Rat, bool) {
	if len(value) > 128 {
		return nil, false
	}
	if _, exponent, ok := strings.Cut(strings.ToLower(value), "e"); ok {
		n, err := strconv.Atoi(exponent)
		if err != nil || n < -1000 || n > 1000 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(value)
}

func jsonAtPointer(data json.RawMessage, pointer string) (json.RawMessage, error) {
	if pointer == "" {
		return data, nil
	}
	if pointer[0] != '/' {
		return nil, errors.New("JSON Pointer must begin with /")
	}
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, part := range strings.Split(pointer[1:], "/") {
		for i := 0; i < len(part); i++ {
			if part[i] == '~' && (i+1 == len(part) || (part[i+1] != '0' && part[i+1] != '1')) {
				return nil, errors.New("invalid JSON Pointer escape")
			}
		}
		key := unescape.Replace(part)
		if len(data) > 0 && data[0] == '[' {
			var values []json.RawMessage
			index, err := strconv.Atoi(key)
			if err != nil || index < 0 || strconv.Itoa(index) != key ||
				json.Unmarshal(data, &values) != nil || index >= len(values) {
				return nil, fmt.Errorf("JSON Pointer array index %q is unavailable", key)
			}
			data = values[index]
		} else {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				return nil, fmt.Errorf("JSON Pointer could not read field %q", key)
			}
			data = fields[key]
			if len(data) == 0 {
				return nil, fmt.Errorf("JSON Pointer field %q is missing", key)
			}
		}
	}
	return data, nil
}

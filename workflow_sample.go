package main

import (
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
)

// Keep a bounded example for field selection even when the debug log clips
// stdout in the middle of a JSON document. The runtime still uses full values.
func workflowOutputSample(output string) json.RawMessage {
	decoder := json.NewDecoder(strings.NewReader(strings.TrimPrefix(strings.TrimSpace(output), "\uFEFF")))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil
	}
	remaining := 1600
	data, _ := json.Marshal(trimOutputSample(value, &remaining, 0))
	return data
}

func trimOutputSample(value any, remaining *int, depth int) any {
	*remaining = *remaining - 1
	switch item := value.(type) {
	case map[string]any:
		sample := make(map[string]any)
		if depth < 10 {
			for _, key := range slices.Sorted(maps.Keys(item)) {
				if *remaining <= 0 {
					break
				}
				if len(key) <= 256 {
					sample[key] = trimOutputSample(item[key], remaining, depth+1)
				}
			}
		}
		return sample
	case []any:
		if len(item) == 0 || depth >= 10 || *remaining <= 0 {
			return []any{}
		}
		return []any{trimOutputSample(item[0], remaining, depth+1)}
	case string:
		if len(item) > 128 {
			return strings.ToValidUTF8(item[:128], "�") + "…"
		}
	}
	return value
}

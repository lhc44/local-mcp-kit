package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	historyLimit    = 50
	traceFieldLimit = 8192
)

type RunRecord struct {
	RowCount    *int        `json:"rowCount,omitempty"`
	Title       string      `json:"title,omitempty"`
	Kind        string      `json:"kind,omitempty"`
	ExitCode    *int        `json:"exitCode,omitempty"`
	Saved       bool        `json:"savedDetails,omitempty"`
	ArgsOmitted bool        `json:"argumentsOmitted,omitempty"`
	Name        string      `json:"name"`
	At          time.Time   `json:"at"`
	Source      string      `json:"source"`
	Revision    string      `json:"revision"`
	ElapsedMS   int64       `json:"elapsedMs"`
	Status      string      `json:"status"`
	Failed      string      `json:"failedStep,omitempty"`
	Trace       []StepTrace `json:"trace,omitempty"`
	Arguments   string      `json:"arguments,omitempty"`
	Output      string      `json:"output,omitempty"`
	ErrorOutput string      `json:"errorOutput,omitempty"`
}

type StepTrace struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Tool        string          `json:"tool,omitempty"`
	Status      string          `json:"status"`
	Reason      string          `json:"reason,omitempty"`
	ElapsedMS   int64           `json:"elapsedMs"`
	Input       string          `json:"input,omitempty"`
	Output      string          `json:"output,omitempty"`
	Sample      json.RawMessage `json:"sample,omitempty"`
	ErrorOutput string          `json:"errorOutput,omitempty"`
	Variable    string          `json:"variable,omitempty"`
	Before      string          `json:"before,omitempty"`
	After       string          `json:"after,omitempty"`
}

type runOptions struct {
	source  string
	debug   bool
	observe func(StepTrace)
}

type runOptionsKey struct{}

func withRunOptions(ctx context.Context, options runOptions) context.Context {
	return context.WithValue(ctx, runOptionsKey{}, options)
}

func clipTrace(value string) string {
	if len(value) <= traceFieldLimit {
		return value
	}
	return strings.ToValidUTF8(value[:traceFieldLimit], "�") + "…"
}

func traceJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return clipTrace(string(data))
}

func (entry *RunRecord) finish(ctx context.Context, started time.Time, result Result, details bool, args map[string]json.RawMessage) {
	entry.ElapsedMS, entry.Status, entry.Failed = time.Since(started).Milliseconds(), "success", result.Failed
	if result.Error != "" || result.ExitCode != 0 {
		entry.Status = "failed"
		if ctx.Err() != nil {
			entry.Status = "cancelled"
		}
	}
	if result.ExitCode >= 0 {
		entry.ExitCode = &result.ExitCode
	}
	if !details {
		return
	}
	entry.Saved = true
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	data, err := json.Marshal(args)
	if err == nil && len(data) <= traceFieldLimit {
		entry.Arguments = string(data)
	} else {
		entry.ArgsOmitted = true
	}
	entry.Output = clipTrace(result.Stdout)
	entry.ErrorOutput = clipTrace(strings.TrimSpace(result.Error + "\n" + result.Stderr))
}

func loadHistory(path string) ([]RunRecord, error) {
	data := struct {
		Runs []RunRecord `json:"runs"`
	}{Runs: []RunRecord{}}
	err := readFileJSON(path, &data)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return data.Runs, err
}

func recordRun(catalog string, entry RunRecord) error {
	path := catalog + ".history.json"
	return withConfigLock(path, func() error {
		runs, err := loadHistory(path)
		if err != nil {
			return err
		}
		return saveHistory(path, append(runs, entry))
	})
}

func saveHistory(path string, runs []RunRecord) error {
	slices.SortStableFunc(runs, func(a, b RunRecord) int { return b.At.Compare(a.At) })
	runs = runs[:min(historyLimit, len(runs))]
	for {
		data, err := json.Marshal(map[string][]RunRecord{"runs": runs})
		if err != nil {
			return err
		}
		if len(data)+1 <= maxFile {
			return atomicWrite(path, append(data, '\n'))
		}
		if len(runs) == 1 && runs[0].Saved {
			// Control characters can expand on encoding. Retain the summary.
			runs[0].Trace, runs[0].Arguments, runs[0].Output, runs[0].ErrorOutput = nil, "", "", ""
			runs[0].Saved, runs[0].ArgsOmitted = false, false
		} else {
			runs = runs[:len(runs)-1]
		}
	}
}

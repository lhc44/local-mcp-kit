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
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Tool        string `json:"tool,omitempty"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`
	ElapsedMS   int64  `json:"elapsedMs"`
	Input       string `json:"input,omitempty"`
	Output      string `json:"output,omitempty"`
	ErrorOutput string `json:"errorOutput,omitempty"`
	Variable    string `json:"variable,omitempty"`
	Before      string `json:"before,omitempty"`
	After       string `json:"after,omitempty"`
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
		runs = append(runs, entry)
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
			if len(runs) == 1 {
				// Control characters can expand on encoding. Retain the summary.
				runs[0].Trace, runs[0].Arguments, runs[0].Output, runs[0].ErrorOutput = nil, "", "", ""
			} else {
				runs = runs[:len(runs)-1]
			}
		}
	})
}

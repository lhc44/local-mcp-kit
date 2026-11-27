package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"
)

const statsLimit = 256

type CallStats struct {
	Calls     uint64    `json:"calls"`
	Succeeded uint64    `json:"succeeded"`
	Failed    uint64    `json:"failed"`
	TotalMS   uint64    `json:"totalMs"`
	LastMS    uint64    `json:"lastMs"`
	LastAt    time.Time `json:"lastAt"`
}

type Stats struct {
	Totals CallStats            `json:"totals"`
	Items  map[string]CallStats `json:"items"`
}

func loadStats(path string) (Stats, error) {
	data := Stats{Items: make(map[string]CallStats)}
	err := readFileJSON(path, &data)
	if errors.Is(err, os.ErrNotExist) {
		return data, nil
	}
	if data.Items == nil {
		data.Items = make(map[string]CallStats)
	}
	return data, err
}

func (stats *CallStats) record(ms uint64, succeeded bool, at time.Time) {
	stats.Calls++
	if succeeded {
		stats.Succeeded++
	} else {
		stats.Failed++
	}
	stats.TotalMS += ms
	stats.LastMS = ms
	stats.LastAt = at
}

func recordStats(path, name string, duration time.Duration, success bool) error {
	return withConfigLock(path, func() error {
		data, err := loadStats(path)
		if err != nil {
			return err
		}
		ms := uint64(duration.Milliseconds())
		at := time.Now().UTC()
		item := data.Items[name]
		item.record(ms, success, at)
		data.Items[name] = item
		data.Totals.record(ms, success, at)
		if len(data.Items) > statsLimit {
			names := make([]string, 0, len(data.Items))
			for key := range data.Items {
				names = append(names, key)
			}
			slices.SortFunc(names, func(a, b string) int {
				if order := data.Items[a].LastAt.Compare(data.Items[b].LastAt); order != 0 {
					return order
				}
				return cmp.Compare(a, b)
			})
			for _, old := range names[:len(names)-statsLimit] {
				delete(data.Items, old)
			}
		}
		payload, err := json.Marshal(data)
		if err != nil {
			return err
		}
		return atomicWrite(path, append(payload, '\n'))
	})
}

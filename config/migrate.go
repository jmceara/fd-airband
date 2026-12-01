package config

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrFutureVersion means the file was written by a newer build than this one.
var ErrFutureVersion = errors.New("config: airband.json version is newer than this build supports")

// step upgrades a decoded document from version n to n+1 in place.
type step func(doc map[string]any) error

// steps maps a version n to its upgrade to n+1. Version 1 is the first
// schema, so there is nothing to upgrade yet; the table exists so the next
// schema change is one entry plus a test.
var steps = map[int]step{}

// Migrate upgrades raw airband.json bytes to CurrentVersion and returns the
// upgraded bytes. A document without "version" is taken as version 1 (the
// field was always meant to be there). Identity for version 1.
func Migrate(data []byte) ([]byte, error) {
	return migrateTo(data, CurrentVersion, steps)
}

func migrateTo(data []byte, target int, table map[int]step) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("config: parse airband.json: %w", err)
	}
	ver := 1
	if v, ok := doc["version"]; ok {
		f, isNum := v.(float64)
		if !isNum || f != float64(int(f)) || f < 1 {
			return nil, errors.New("config: version must be a positive integer")
		}
		ver = int(f)
	}
	if ver > target {
		return nil, fmt.Errorf("%w (file %d, build %d)", ErrFutureVersion, ver, target)
	}
	if ver == target {
		if _, ok := doc["version"]; ok {
			return data, nil // already current: keep bytes untouched
		}
	}
	for ; ver < target; ver++ {
		st, ok := table[ver]
		if !ok {
			return nil, fmt.Errorf("config: no migration from version %d", ver)
		}
		if err := st(doc); err != nil {
			return nil, fmt.Errorf("config: migrate v%d to v%d: %w", ver, ver+1, err)
		}
		doc["version"] = float64(ver + 1)
	}
	doc["version"] = float64(target)
	return json.MarshalIndent(doc, "", "  ")
}

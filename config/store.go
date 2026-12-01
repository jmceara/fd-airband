package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// saveMu serialises Saves so two concurrent writers never interleave temp files.
var saveMu sync.Mutex

// Load reads, migrates, defaults and validates the file at path. A missing
// file returns an error matching os.ErrNotExist; callers wanting a first-run
// config use LoadOrDefault.
func Load(path string) (*Config, error) {
	data, err := readFile(path)
	if err != nil {
		return nil, err
	}
	return Decode(data)
}

// LoadOrDefault returns Default() when the file does not exist.
func LoadOrDefault(path string) (*Config, error) {
	c, err := Load(path)
	if err != nil && os.IsNotExist(err) {
		return Default(), nil
	}
	return c, err
}

// Decode parses airband.json bytes: migrate, strict decode (unknown keys are
// errors so typos do not vanish silently), defaults, validate.
func Decode(data []byte) (*Config, error) {
	data, err := Migrate(data)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: decode airband.json: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("config: trailing data after the JSON document")
	}
	c.ApplyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Encode returns the bytes Save would write: validated, indented, with a
// trailing newline. Advanced is omitted when absent (omitempty on a pointer).
func Encode(c *Config) ([]byte, error) {
	cp := *c
	cp.ApplyDefaults()
	if err := cp.Validate(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(&cp, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("config: encode airband.json: %w", err)
	}
	return append(data, '\n'), nil
}

// Save validates c and writes it atomically: temp file in the same directory
// (mode 0600: it holds the Icecast password), fsync, rename over the target.
// A reader or the watcher therefore never sees a truncated file.
func Save(path string, c *Config) error {
	_, err := save(path, c)
	return err
}

func save(path string, c *Config) ([]byte, error) {
	data, err := Encode(c)
	if err != nil {
		return nil, err
	}
	saveMu.Lock()
	defer saveMu.Unlock()

	tmp, err := os.CreateTemp(filepath.Dir(path), ".airband.json.tmp-*")
	if err != nil {
		return nil, fmt.Errorf("config: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // no-op after a successful rename

	if err := tmp.Chmod(0o600); err != nil && !isChmodUnsupported(err) {
		tmp.Close()
		return nil, fmt.Errorf("config: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("config: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("config: fsync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("config: close temp file: %w", err)
	}
	if err := renameFile(tmpName, path); err != nil {
		return nil, fmt.Errorf("config: rename into place: %w", err)
	}
	return data, nil
}

// isChmodUnsupported tolerates filesystems/OSes where the mode cannot be set.
func isChmodUnsupported(err error) bool { return os.IsPermission(err) }

func contentHash(data []byte) [sha256.Size]byte { return sha256.Sum256(data) }

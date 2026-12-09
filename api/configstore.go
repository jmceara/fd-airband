package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/jmceara/fd-airband/config"
)

// ConfigStore holds the configuration in force. Reads are one atomic load
// (polled endpoints never touch the file); Update runs one change at a time:
// copy, mutate, validate, save atomically, apply, publish.
//
// Apply makes a change current without writing the file (the settings page's
// Apply button): it lasts until a restart, a Revert or the next Update, which
// saves everything in force. saved is the document of the file, kept so that
// Revert can go back to it and Unsaved can tell the page.
type ConfigStore struct {
	path  string
	apply func(*config.Config) error

	mu    sync.Mutex
	cur   atomic.Pointer[config.Config]
	saved *config.Config // guarded by mu
	dirty atomic.Bool    // cur differs from saved (read without the lock by GET config)
}

// NewConfigStore returns a store starting at initial (nil = config.Default()).
// path is airband.json ("" keeps changes in memory only: tests). apply pushes
// a new configuration to the engine, the router and the live hub; it may be nil.
func NewConfigStore(path string, initial *config.Config, apply func(*config.Config) error) *ConfigStore {
	if initial == nil {
		initial = config.Default()
	}
	s := &ConfigStore{path: path, apply: apply}
	s.cur.Store(cloneConfig(initial))
	s.saved = cloneConfig(initial)
	return s
}

// Current returns the configuration in force. Read-only: never modify it.
func (s *ConfigStore) Current() *config.Config { return s.cur.Load() }

// Update applies fn to a copy of the current configuration and makes the
// result current if it validates and saves. fn's error aborts the change and
// is returned as is. An error from the apply hook is returned after the new
// configuration was saved and published (the file is the source of truth).
func (s *ConfigStore) Update(fn func(*config.Config) error) (*config.Config, error) {
	return s.change(fn, true)
}

// Apply is Update without writing the file: the change is in force until a
// restart, a Revert or the next Update (which saves it with everything else).
func (s *ConfigStore) Apply(fn func(*config.Config) error) (*config.Config, error) {
	return s.change(fn, false)
}

// Revert makes the document of the file current again (Cancel after Apply)
// and returns it. Without changes in force it does nothing.
func (s *ConfigStore) Revert() (*config.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty.Load() {
		return s.cur.Load(), nil
	}
	next := cloneConfig(s.saved)
	s.cur.Store(next)
	s.dirty.Store(false)
	if s.apply != nil {
		if err := s.apply(next); err != nil {
			return next, fmt.Errorf("apply: %w", err)
		}
	}
	return next, nil
}

// Unsaved reports whether the configuration in force differs from the saved
// one (an Apply not followed by an Update).
func (s *ConfigStore) Unsaved() bool { return s.dirty.Load() }

// sameConfig reports whether two documents are equal (as their JSON).
func sameConfig(a, b *config.Config) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

func (s *ConfigStore) change(fn func(*config.Config) error, persist bool) (*config.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneConfig(s.cur.Load())
	if err := fn(next); err != nil {
		return nil, err
	}
	next.ApplyDefaults()
	if err := next.Validate(); err != nil {
		return nil, err
	}
	if persist {
		if s.path != "" {
			if err := config.Save(s.path, next); err != nil {
				return nil, err
			}
		}
		s.saved = cloneConfig(next)
	}
	s.cur.Store(next)
	s.dirty.Store(!persist && !sameConfig(next, s.saved))
	if s.apply != nil {
		if err := s.apply(next); err != nil {
			return next, fmt.Errorf("apply: %w", err)
		}
	}
	return next, nil
}

// Reloaded is the config.Watch OnChange hook: a configuration read back from
// the file (edited by hand, or our own save seen again) becomes current and is
// applied, unless it equals the current one.
func (s *ConfigStore) Reloaded(c *config.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = cloneConfig(c) // what the file holds now
	s.dirty.Store(false)
	if sameConfig(c, s.cur.Load()) {
		return nil
	}
	next := cloneConfig(c)
	s.cur.Store(next)
	if s.apply != nil {
		return s.apply(next)
	}
	return nil
}

// cloneConfig deep-copies c (secrets included: JSON keeps their real value).
func cloneConfig(c *config.Config) *config.Config {
	data, err := json.Marshal(c)
	if err != nil {
		panic("api: config does not marshal: " + err.Error())
	}
	var out config.Config
	if err := json.Unmarshal(data, &out); err != nil {
		panic("api: config does not unmarshal: " + err.Error())
	}
	return &out
}

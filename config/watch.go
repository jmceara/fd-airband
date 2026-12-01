package config

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

// DefaultDebounce is how long the watcher waits after the last file event
// before reading the file (editors and atomic saves emit several events).
const DefaultDebounce = 200 * time.Millisecond

// WatchOptions tunes Watch.
type WatchOptions struct {
	// Debounce overrides DefaultDebounce.
	Debounce time.Duration
	// OnChange receives every successfully loaded config whose bytes differ
	// from the last content the watcher has seen. Required.
	OnChange func(*Config)
	// OnReady is called once, when the directory is being watched and the
	// content that counts as already seen has been read. A caller that loaded
	// the file earlier re-reads it here to catch an edit made in between.
	// Optional.
	OnReady func()
	// OnError receives load/validation failures of a changed file (the previous
	// config stays in force). Optional.
	OnError func(error)
}

// Watch watches the directory of path (not the file: an atomic save renames a
// temp file over it and a file-level watch goes deaf) and calls
// OnChange when the content actually changed. The content present at the
// start counts as already seen. It blocks until ctx is cancelled.
func Watch(ctx context.Context, path string, opts WatchOptions) error {
	if opts.OnChange == nil {
		return errors.New("config: Watch needs OnChange")
	}
	if opts.Debounce <= 0 {
		opts.Debounce = DefaultDebounce
	}
	dir, base := filepath.Dir(path), filepath.Base(path)

	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	if err := w.Add(dir); err != nil {
		return err
	}

	var last [sha256.Size]byte
	haveLast := false
	if data, err := readFile(path); err == nil {
		last, haveLast = contentHash(data), true
	}

	if opts.OnReady != nil {
		opts.OnReady()
	}

	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	pending := false

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if filepath.Base(ev.Name) != base {
				continue
			}
			if pending && !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(opts.Debounce)
			pending = true
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			if opts.OnError != nil {
				opts.OnError(err)
			}
		case <-timer.C:
			pending = false
			data, err := readFile(path)
			if err != nil {
				continue // file removed or mid-rename: the next event will tell
			}
			h := contentHash(data)
			if haveLast && h == last {
				continue // same bytes (for example our own save already applied)
			}
			last, haveLast = h, true
			c, err := Decode(data)
			if err != nil {
				if opts.OnError != nil {
					opts.OnError(err)
				}
				continue
			}
			opts.OnChange(c)
		}
	}
}

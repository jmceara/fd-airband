package output

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Retention bounds a recordings directory.
type Retention struct {
	MaxAge   time.Duration // 0 = no age limit
	MaxBytes int64         // 0 = no size limit
	Now      time.Time
	// Skip reports further files that must not be deleted. Recordings being
	// written by an output of this process never are.
	Skip func(path string) bool
	// OnRemove is told each deleted file.
	OnRemove func(path string)
	// Match selects the files the sweep manages by name (nil = recordings:
	// *.wav, *.mp3, *.ogg, *.opus).
	Match func(name string) bool
}

// SweepResult is what one sweep did.
type SweepResult struct {
	Removed int
	Freed   int64
	Kept    int64 // bytes of recordings left
}

// Sweep deletes recordings (*.wav, *.mp3, *.ogg, *.opus) under dir older than MaxAge
// (by modification time), then the oldest ones until the rest fit MaxBytes,
// then empty day directories. It touches nothing else in dir. Errors on
// single entries are collected and the sweep goes on.
func Sweep(dir string, rt Retention) (SweepResult, error) {
	type file struct {
		path string
		mod  time.Time
		size int64
	}
	match := rt.Match
	if match == nil {
		match = isRecording
	}
	var files []file
	var errs []error
	var res SweepResult
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != dir {
				errs = append(errs, err)
			}
			return nil
		}
		if d.IsDir() || !match(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		files = append(files, file{p, info.ModTime(), info.Size()})
		return nil
	})
	if walkErr != nil {
		return res, walkErr
	}
	slices.SortFunc(files, func(a, b file) int { return a.mod.Compare(b.mod) })
	var total int64
	for _, f := range files {
		total += f.size
	}
	remove := func(f file) bool {
		if fileClaimed(f.path) || rt.Skip != nil && rt.Skip(f.path) {
			return false
		}
		if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			return false
		}
		res.Removed++
		res.Freed += f.size
		total -= f.size
		if rt.OnRemove != nil {
			rt.OnRemove(f.path)
		}
		return true
	}
	kept := files[:0]
	for _, f := range files {
		if rt.MaxAge > 0 && rt.Now.Sub(f.mod) > rt.MaxAge && remove(f) {
			continue
		}
		kept = append(kept, f)
	}
	for _, f := range kept { // oldest first
		if rt.MaxBytes <= 0 || total <= rt.MaxBytes {
			break
		}
		remove(f)
	}
	res.Kept = total
	removeEmptyDirs(dir)
	return res, errors.Join(errs...)
}

func isRecording(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".wav", ".mp3", ".ogg", ".opus":
		return true
	}
	return false
}

// removeEmptyDirs removes empty sub-directories of dir (never dir itself).
func removeEmptyDirs(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		removeEmptyDirs(p)
		if sub, err := os.ReadDir(p); err == nil && len(sub) == 0 {
			os.Remove(p)
		}
	}
}

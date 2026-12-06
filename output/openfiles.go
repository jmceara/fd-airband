package output

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// openFiles are the recordings being written by any output of this process.
// Outputs may share a directory, so no sweep may delete one of them. Counted:
// two writers may claim the same name while one of them finds it taken.
var openFiles = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// claimFile protects path from every retention sweep until release is called.
// Claim before creating the file.
func claimFile(path string) (release func()) {
	k := fileKey(path)
	openFiles.Lock()
	openFiles.n[k]++
	openFiles.Unlock()
	return sync.OnceFunc(func() {
		openFiles.Lock()
		defer openFiles.Unlock()
		if openFiles.n[k]--; openFiles.n[k] <= 0 {
			delete(openFiles.n, k)
		}
	})
}

func fileClaimed(path string) bool {
	k := fileKey(path)
	openFiles.Lock()
	defer openFiles.Unlock()
	return openFiles.n[k] > 0
}

// fileKey makes two spellings of one path compare equal: relative or not, and
// on Windows whatever the case.
func fileKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

package output

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// emptyDirWait bounds how long removeEmptyDir waits for a directory that reads empty but cannot be
// removed yet; emptyDirPause is the pause between attempts.
const (
	emptyDirWait  = 500 * time.Millisecond
	emptyDirPause = 5 * time.Millisecond
)

// removeEmptyDir removes dir when it is empty and leaves it otherwise.
//
// On Windows a file-system filter driver (antivirus backup or scanning) can keep a just-deleted
// file alive for a few milliseconds after its last handle is closed: the directory then lists no
// entries, yet removing it fails with "directory not empty". While the directory reads empty the
// removal is retried for up to emptyDirWait; a directory that lists an entry is left at once, so
// the usual case (other files still in it) costs one failed call, as before.
func removeEmptyDir(dir string) {
	deadline := time.Now().Add(emptyDirWait)
	for {
		err := os.Remove(dir)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return
		}
		if ents, rerr := os.ReadDir(dir); rerr != nil || len(ents) > 0 || time.Now().After(deadline) {
			return
		}
		time.Sleep(emptyDirPause)
	}
}

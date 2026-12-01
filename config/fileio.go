package config

import (
	"os"
	"time"
)

// On Windows a file that another goroutine is replacing with os.Rename (or is
// reading while we rename over it) fails for a moment with a sharing
// violation / access denied. Both sides retry briefly so a save never fails a
// concurrent Load (the watcher, the API) and vice versa. On other systems
// isTransientShareError is always false and nothing is retried.
const shareRetries = 40

func readFile(path string) ([]byte, error) {
	var (
		data []byte
		err  error
	)
	for i := 0; i < shareRetries; i++ {
		data, err = os.ReadFile(path)
		if err == nil || !isTransientShareError(err) {
			return data, err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return data, err
}

func renameFile(from, to string) error {
	var err error
	for i := 0; i < shareRetries; i++ {
		err = os.Rename(from, to)
		if err == nil || !isTransientShareError(err) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return err
}

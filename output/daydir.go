package output

import (
	"errors"
	"io/fs"
	"os"
)

// dayDirAttempts bounds how often inDayDir starts over; sweeps are minutes
// apart, so losing the directory twice in a row is already unlikely.
const dayDirAttempts = 10

// inDayDir makes the day directory dir and runs create, which makes a file in
// it. A retention sweep (this output's, or another's covering the same tree)
// removes empty directories and so can take dir away in between: both steps are
// then done again. made, when set, runs between them (tests).
func inDayDir(dir string, made func(), create func() error) error {
	for attempt := 1; ; attempt++ {
		err := os.MkdirAll(dir, 0o755)
		if err == nil {
			if made != nil {
				made()
			}
			err = create()
		}
		if err == nil || attempt == dayDirAttempts || !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
}

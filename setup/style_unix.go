//go:build !windows

package setup

import "os"

// enableColors: terminals other than the Windows console take escape sequences as they are.
func enableColors(*os.File) bool { return true }

//go:build !windows && !linux && !darwin

package setup

import "os"

// IsTerminal is unknown here: nothing is ever asked.
func IsTerminal(*os.File) bool { return false }

// OwnConsole is a Windows matter.
func OwnConsole() bool { return false }

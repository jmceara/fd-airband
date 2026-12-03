package setup

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableColors turns on escape sequences in the console window.
func enableColors(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}

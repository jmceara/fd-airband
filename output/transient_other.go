//go:build !windows

package output

// transientFSError is false off Windows: no error of a directory walk there clears up by itself.
func transientFSError(error) bool { return false }

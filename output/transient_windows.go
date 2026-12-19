//go:build windows

package output

import (
	"errors"
	"syscall"
)

// errorSharingViolation is ERROR_SHARING_VIOLATION (winerror.h).
const errorSharingViolation = syscall.Errno(32)

// transientFSError reports an error that goes away on its own: another process (an antivirus
// filter, an indexer) holds the file or folder without sharing it for a moment.
func transientFSError(err error) bool { return errors.Is(err, errorSharingViolation) }

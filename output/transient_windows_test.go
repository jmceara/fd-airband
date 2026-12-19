//go:build windows

package output

import (
	"io/fs"
	"testing"
)

// A folder held without sharing for a moment is read again by Sweep (T-172 found it under load).
func TestAllTransient_SharingViolation_Regression2026(t *testing.T) {
	err := &fs.PathError{Op: "open", Path: "d", Err: errorSharingViolation}
	if !allTransient([]error{err, err}) {
		t.Fatal("a sharing violation is transient")
	}
	if allTransient([]error{err, fs.ErrPermission}) {
		t.Fatal("a permanent error mixed in must stop the retries")
	}
}

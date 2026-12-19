package output

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmceara/fd-airband/internal/testtmp"
)

func TestRemoveEmptyDir_RemovesOnlyAnEmptyDirectory(t *testing.T) {
	root := testtmp.Dir(t)
	empty, full := filepath.Join(root, "empty"), filepath.Join(root, "full")
	for _, d := range []string{empty, full} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(full, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	removeEmptyDir(empty)
	removeEmptyDir(full)
	removeEmptyDir(filepath.Join(root, "missing"))
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Errorf("empty directory kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(full, "f")); err != nil {
		t.Errorf("directory with a file touched: %v", err)
	}
}

func TestAllTransient_EmptyOrMixedIsNot(t *testing.T) {
	if allTransient(nil) {
		t.Error("no errors counted as transient")
	}
	if allTransient([]error{os.ErrPermission}) {
		t.Error("permission error counted as transient")
	}
}

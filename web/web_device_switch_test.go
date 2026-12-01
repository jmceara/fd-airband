package web

import (
	"io/fs"
	"strings"
	"testing"
)

// The interface never picks dongles by itself: no bulk "use them" in the
// assistant, and each configured dongle has its own on/off switch.
func TestDeviceSwitchAndNoBulkClaim(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(assets, name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if s := read("js/wizard.js"); strings.Contains(s, "claimDevice") || strings.Contains(s, "config.update") {
		t.Error("the assistant must not write devices: the operator chooses them in the Devices tab")
	}
	if !strings.Contains(read("index.html"), `@change="setEnabled(c, $event.target.checked)"`) {
		t.Error("the device card lost its on/off switch")
	}
}

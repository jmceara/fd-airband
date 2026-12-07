package web

import (
	"io/fs"
	"strings"
	"testing"
)

// The Devices tab tells a configured dongle that is no longer plugged in apart
// (only when a device manager scans), can hide it, and can delete its settings.
func TestDevicesAbsentScopeAndRemove(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(assets, name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	js, html := read("js/devices.js"), read("index.html")
	for _, want := range []string{`!!body.managed && !remote && !file && !det`, `scope === "present"`, `ab.devices.scope`} {
		if !strings.Contains(js, want) {
			t.Errorf("devices.js lost %q", want)
		}
	}
	for _, want := range []string{`x-show="!c.remote"`, `@change="setScope($event.target.value)"`, `$t('dev.remove_cfg')`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lost %q", want)
		}
	}
	for _, lang := range []string{"en", "pt", "es"} {
		loc := read("locales/" + lang + ".json")
		for _, k := range []string{"dev.scope", "dev.scope_all", "dev.scope_present", "dev.scope_hint", "dev.remove_cfg", "dev.remove_cfg_hint", "dev.remove_cfg_here"} {
			if !strings.Contains(loc, `"`+k+`"`) {
				t.Errorf("%s.json lacks %s", lang, k)
			}
		}
	}
}

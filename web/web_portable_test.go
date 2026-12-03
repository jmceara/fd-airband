package web

import (
	"strings"
	"testing"
)

// Settings → "Copy to another machine": the pure helpers of js/portable.js, and the markup that wires them.

const portableScript = b5Stub + `
load("portable.js");
const P = AB.portable;
out.query = [P.query(["channels", "settings"], "merge", false), P.query(["channels"], "replace", true), P.query([], "merge", true),
  P.query(["channels", "everything", "devices"], "merge", false)];
out.counts = [P.counts({ added: ["a", "b"], updated: ["c"], unchanged: [], skipped: ["d"], notes: [{}, {}, {}] }), P.counts(null)];
out.name = [P.fileName(new Date(2026, 11, 3)), P.fileName(new Date(2027, 0, 9))];
out.check = [P.check({ format: "airband-config", version: 1 }), P.check({ format: "airband-config", version: 2 }), P.check({ format: "x", version: 1 }),
  P.check(null), P.check({ format: "airband-config" }), P.check([])];
console.log(JSON.stringify(out));
`

func TestPortableRuntime(t *testing.T) {
	got := runNode(t, portableScript)
	expect(t, got, map[string]any{
		"query": []any{"?sections=channels,settings", "?apply=true&mode=replace&sections=channels", "?apply=true", "?sections=channels,devices"},
		"counts": []any{
			map[string]any{"added": 2, "updated": 1, "unchanged": 0, "skipped": 1, "notes": 3},
			map[string]any{"added": 0, "updated": 0, "unchanged": 0, "skipped": 0, "notes": 0}},
		"name":  []any{"airband-config-2026-12-03.json", "airband-config-2027-01-09.json"},
		"check": []any{"", "set.port_err_version", "set.port_err_format", "set.port_err_format", "set.port_err_format", "set.port_err_format"},
	})
}

func TestPortableMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`x-data="abPortable"`, `src="js/portable.js"`, `@click="doExport()"`, `@click="doExportCsv()"`, `.csv,application/json,text/csv"`, `@click="apply()"`, `x-model="mode"`,
		`type="file" x-ref="file"`, `data-i18n="set.port_title"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	// the import is a dry run first: the Apply button is disabled until the preview says something would change
	if !strings.Contains(html, `:disabled="!canApply"`) {
		t.Error("the Apply button is not tied to the preview")
	}
}

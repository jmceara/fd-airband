package web

import (
	"strings"
	"testing"
)

// One waterfall history per band while the dongle scans. A frame is stored in the history of its own band (centre and
// span, to 1 kHz); nothing is erased when the scan moves on; the page draws one panel per band (a fixed dongle: only its own band).

const b8Script = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
let hook = null, now = 1000;
const win = { AB: { lsGet: () => null, lsSet() {}, t: k => k, i18n: { lang: () => "en" },
    spectrum: { onFrame(fn) { hook = fn; }, onReset(fn) { win.reset = fn; }, poolFactor: () => 1, view: {} },
    viewWindow: (full, v) => full },
  document: { readyState: "complete", getElementById: () => null, addEventListener() {}, dispatchEvent: () => true },
  CustomEvent: function (n, o) { this.type = n; this.detail = o.detail; }, devicePixelRatio: 1 };
win.window = win;
vm.createContext(win);
vm.runInContext(fs.readFileSync(path.join(root, "js", "waterfall.js"), "utf8"), win);
const W = win.AB.waterfall;
W.setClock(() => now);
function frame(centre, span, v) {
  return { bins: new Uint8Array(64).fill(v), centreHz: centre, spanHz: span, floorDb: -120, stepDb: 0.5 };
}
const A = [118000000, 2048000], B = [124000000, 2048000];
const out = {};

// one band only
for (let i = 0; i < 3; i++) hook(frame(A[0], A[1], 10));
out.single = W.windows().map(w => [w.key, w.rows, w.live]);

// the scan moves A -> B -> A: both keep what they had (lowest first), nothing is erased
W.setScanning(true);
for (let i = 0; i < 2; i++) hook(frame(B[0], B[1], 20));
for (let i = 0; i < 4; i++) hook(frame(A[0], A[1], 30));
out.scan = W.windows().map(w => [w.label, w.rows, w.live, w.spanHz]);
out.bandRows = [W.band("118000/2048").hist.len, W.band("124000/2048").hist.len, W.band("1/1")];
// frames of A keep going into A; B is untouched
hook(frame(A[0], A[1], 40));
out.afterA = W.windows().map(w => w.rows);
// a fixed dongle draws only the band its frames come from
W.setScanning(false);
out.fixed = W.windows().map(w => w.key);
W.setScanning(true);

// a band not heard from for a long time leaves the page, then the memory
now += 200000;
hook(frame(A[0], A[1], 1));
out.stale = W.windows().map(w => w.label);
now += 500000;
hook(frame(A[0], A[1], 1));
out.pruned = [W.windows().map(w => w.label), W.band("124000/2048")];

// more than MAX_WINS bands: the least recently updated goes first, never the tuned one
for (let i = 0; i < W.MAX_WINS + 4; i++) { now += 10; hook(frame(100000000 + i * 5000000, 2048000, 5)); }
out.capped = W.windows().length <= W.MAX_WINS;

// another device: everything is dropped
win.reset();
out.reset = W.windows().length;
// each band's history is bounded like the single waterfall of before
out.cap = new W.History(2048).cap;
console.log(JSON.stringify(out));
`

func TestWaterfallKeepsOneHistoryPerBand(t *testing.T) {
	got := runNode(t, b8Script)
	expect(t, got, map[string]any{
		"single":   []any{[]any{"118000/2048", 3, true}},
		"scan":     []any{[]any{"116.98–119.02 MHz", 7, true, 2048000}, []any{"122.98–125.02 MHz", 2, false, 2048000}},
		"bandRows": []any{7, 2, nil},
		"afterA":   []any{8, 2},
		"fixed":    []any{"118000/2048"},
		"stale":    []any{"116.98–119.02 MHz"},
		"pruned":   []any{[]any{"116.98–119.02 MHz"}, nil},
		"capped":   true,
		"reset":    0,
		"cap":      2048,
	})
}

// The markup : no band chips; the page makes one panel per band from a template, a header with
// a collapsible title and a status (the green dot or "N s ago") that disappears with a single band, the context menu, and one set of
// strings. Nothing of the old "pick the band" selector is left.
func TestBandPanelsMarkup(t *testing.T) {
	files := readAll(t)
	html, css, spec, ui := files["index.html"], files["css/airband.css"], files["js/spectrum.js"], files["js/ui.js"]
	for _, want := range []string{`id="panels"`, `<template id="bandPanelTpl">`, `class="bp-title" aria-expanded="true"`, `class="bp-stat"`, `class="ldot"`,
		`class="bp-spec"`, `class="bp-trace"`, `class="bp-wf"`, `class="bp-bands"`, `class="spec-level"`, `id="specMenu"`, `id="tip"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, want := range []string{".band-panel.single .bp-head{display:none}", ".band-panel.collapsed .bp-body{display:none}", ".bp-stat .ldot{", ".spec-menu{", ".tip.pinned{",
		"var(--spec-h)", "var(--wf-h)"} {
		if !strings.Contains(css, want) {
			t.Errorf("airband.css lacks %s", want)
		}
	}
	for _, want := range []string{"function syncPanels()", "function makePanel(", "AB.waterfall.windows()", "wf.indicator(", "AB.waterfall.setScanning(", "function layout()", `"contextmenu"`} {
		if !strings.Contains(spec, want) {
			t.Errorf("spectrum.js lacks %s", want)
		}
	}
	for _, gone := range []string{"shownFrame", "globalAlpha = 0.5", "spec.held", "setView", "showBandOf"} {
		if strings.Contains(spec, gone) {
			t.Errorf("spectrum.js still has %s: every band has its own panel and nothing is dimmed", gone)
		}
	}
	for _, gone := range []string{"wf-wins", "abWfWins", "wchip", "wf.wins_hint", `id="wf"`, `id="spec"`, `id="specTrace"`} {
		if strings.Contains(html, gone) || strings.Contains(css, gone) || strings.Contains(ui, gone) {
			t.Errorf("the old band selector / single-plot ids are still there: %s", gone)
		}
	}
	for _, l := range []string{"en", "pt", "es"} {
		loc := files["locales/"+l+".json"]
		for _, k := range []string{"panel.live", "panel.ago_s", "panel.ago_min", "spec.menu_add", "spec.menu_edit", "spec.hint_touch", "spec.hint", "spec.tip_click"} {
			if !strings.Contains(loc, `"`+k+`"`) {
				t.Errorf("%s.json lacks %s", l, k)
			}
		}
		for _, k := range []string{`"wf.wins"`, `"wf.wins_hint"`, `"wf.live"`, `"spec.held"`} {
			if strings.Contains(loc, k) {
				t.Errorf("%s.json still has %s", l, k)
			}
		}
	}
}

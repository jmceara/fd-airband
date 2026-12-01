package web

import (
	"strings"
	"testing"
)

// the channel bands over the waterfall and the level bar, each behind its own switch in Settings > Waterfall (both off =
// the design), and a visible hint under every option of the Devices cards (captions on every device).

const b7Script = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
function mem(initial) {
  const m = Object.assign({}, initial || {});
  return { m, get: k => (k in m ? m[k] : null), set: (k, v) => { m[k] = String(v); } };
}
function canvas(w, h) {
  const calls = [];
  const ctx = new Proxy({}, { get: (t, k) => (...a) => { calls.push(String(k)); }, set: () => true });
  return { clientWidth: w, clientHeight: h, width: 0, height: 0, getContext: () => ctx, calls };
}
function boot(store, wfBandsCanvas) {
  const events = [];
  const els = { wf: canvas(400, 100), wfBands: wfBandsCanvas };
  const win = { AB: { lsGet: store.get, lsSet: store.set, t: k => k, i18n: { lang: () => "pt" }, spectrum: { onFrame() {}, onReset() {}, poolFactor: () => 1 } },
    document: { readyState: "complete", getElementById: id => els[id] || null, addEventListener() {}, dispatchEvent: e => { events.push(e.detail); return true; } },
    CustomEvent: function (n, o) { this.type = n; this.detail = o.detail; }, devicePixelRatio: 1 };
  win.window = win;
  vm.createContext(win);
  vm.runInContext(fs.readFileSync(path.join(root, "js", "waterfall.js"), "utf8"), win);
  return { AB: win.AB, events, els, p: new win.AB.waterfall.Painter(els.wf, wfBandsCanvas) };
}
const count = (c, k) => c.calls.filter(x => x === k).length;
const out = {};

// 1. nothing saved: both switches off, the design's range, no band drawn
let st = mem(), bc = canvas(400, 100), t = boot(st, bc);
out.defaults = [t.AB.waterfall.bands(), t.AB.waterfall.levelControl(), t.AB.waterfall.range()];
const markers = [{ id: "a", name: "Tower", hz: 118100000, half: 4000, open: false }, { id: "b", name: "App", hz: 119000000, half: 4000, open: true }];
const win1 = { startHz: 117800000, endHz: 119800000 };
t.p.drawBands(markers, win1, 1);
out.offDraws = count(bc, "fillRect") + count(bc, "fillText");

// 2. bands on: remembered, drawn (a fill and two edges per band, and a name), and not redrawn while nothing changed
t.AB.waterfall.setBands(true);
out.savedBands = st.m["ab-wf-bands"];
t.p.drawBands(markers, win1, 1);
const first = count(bc, "fillRect");
out.draw = [first, count(bc, "fillText"), (t.p.drawBands(markers, win1, 1), count(bc, "fillRect") === first)];
t.p.drawBands(markers, win1, 2); // the channels changed: drawn again
out.redrawn = count(bc, "fillRect") === first * 2;
const before = count(bc, "fillRect");
t.p.drawBands([{ id: "z", name: "Far", hz: 130000000, half: 4000, open: false }], win1, 3); // outside the window
out.outside = count(bc, "fillRect") - before;
t.AB.waterfall.setBands(false);
const n0 = count(bc, "fillRect");
t.p.drawBands(markers, win1, 3);
out.cleared = [count(bc, "fillRect") === n0, count(bc, "clearRect") > 0, st.m["ab-wf-bands"]];

// 3. level control: a saved range only counts while the switch is on; "off" restores the design's range
st = mem({ "ab-wf-range": "-110,-60", "ab-wf-level": "0" });
t = boot(st, canvas(400, 100));
out.ignoredRange = t.AB.waterfall.range();
st = mem({ "ab-wf-range": "-110,-60", "ab-wf-level": "1", "ab-wf-bands": "1" });
t = boot(st, canvas(400, 100));
const W = t.AB.waterfall;
out.restoredRange = [W.range(), W.levelControl(), W.bands()];
out.refused = [W.setRange(-100, -95), W.range()];
out.accepted = [W.setRange(-100, -60), W.range(), st.m["ab-wf-range"]];
W.resetRange();
out.reset = W.range();
W.setRange(-100, -60);
t.events.length = 0;
W.setLevelControl(false);
out.off = [W.range(), st.m["ab-wf-level"], st.m["ab-wf-range"], t.events.length > 0 && t.events[t.events.length - 1].on === false];
W.setLevelControl(true);
out.on = [st.m["ab-wf-level"], t.events[t.events.length - 1].on];
out.index = [W.colorIndex(-95, { minDb: -95, maxDb: -45 }), W.colorIndex(-45, { minDb: -95, maxDb: -45 }), W.colorIndex(-70, { minDb: -80, maxDb: -60 })];
console.log(JSON.stringify(out));
`

func TestWaterfallBandsAndLevelControlRuntime(t *testing.T) {
	got := runNode(t, b7Script)
	expect(t, got, map[string]any{
		"defaults":      []any{false, false, map[string]any{"minDb": -95, "maxDb": -45}},
		"offDraws":      0,
		"savedBands":    "1",
		"draw":          []any{6, 2, true},
		"redrawn":       true,
		"outside":       0,
		"cleared":       []any{true, true, "0"},
		"ignoredRange":  map[string]any{"minDb": -95, "maxDb": -45},
		"restoredRange": []any{map[string]any{"minDb": -110, "maxDb": -60}, true, true},
		"refused":       []any{false, map[string]any{"minDb": -110, "maxDb": -60}},
		"accepted":      []any{true, map[string]any{"minDb": -100, "maxDb": -60}, "-100,-60"},
		"reset":         map[string]any{"minDb": -95, "maxDb": -45},
		"off":           []any{map[string]any{"minDb": -95, "maxDb": -45}, "0", "-95,-45", true},
		"on":            []any{"1", true},
		"index":         []any{0, 255, 128},
	})
}

// The markup: the overlay canvas sits over each panel's waterfall canvas in a wrapper that adds nothing to the layout, the level bar is hidden until its switch
// is on, and the two switches live in a Waterfall card of Settings with a hint each.
func TestWaterfallOptionsMarkup(t *testing.T) {
	files := readAll(t)
	html, css := files["index.html"], files["css/airband.css"]
	for _, want := range []string{`<div class="wf-stack">`, `<canvas class="bp-bands" aria-hidden="true"></canvas>`, `x-data="abWfRange"`, `x-show="on"`,
		`@ab:wf-level.document="sync()"`, `data-i18n="wf.reset"`, `@click="reset()"`, `x-model="wfBands"`, `x-model="wfLevel"`, `data-i18n="set.wf_bands_hint"`,
		`data-i18n="set.wf_level_hint"`, `data-i18n="set.wf_title"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if !strings.Contains(html, `<div class="wf-stack">`+"\n"+`                  <canvas class="bp-wf"`) {
		t.Error(".bp-wf must be the first child of .wf-stack")
	}
	for _, want := range []string{".bp-bands{position:absolute", "pointer-events:none", ".wf-stack{position:relative}", ".wf-range{display:flex;flex-wrap:wrap"} {
		if !strings.Contains(css, want) {
			t.Errorf("airband.css lacks %s", want)
		}
	}
	ui := files["js/ui.js"]
	for _, want := range []string{`"abWfRange"`, "AB.waterfall.resetRange()", "wf.err"} {
		if !strings.Contains(ui, want) {
			t.Errorf("ui.js lacks %s", want)
		}
	}
	if !strings.Contains(files["js/spectrum.js"], "P.painter.drawBands(markers, win, S.markersVersion)") {
		t.Error("the spectrum loop does not feed the waterfall bands")
	}
	st := files["js/settings.js"]
	for _, want := range []string{"AB.waterfall.setBands(this.wfBands)", "AB.waterfall.setLevelControl(this.wfLevel)"} {
		if !strings.Contains(st, want) {
			t.Errorf("settings.js lacks %s", want)
		}
	}
	// the palette is untouched: the receiver stops are the design's seven
	if !strings.Contains(files["js/waterfall.js"], "receiver: [[7, 11, 22], [12, 28, 74], [20, 70, 150], [30, 150, 190], [90, 210, 200], [240, 230, 120], [255, 255, 255]]") {
		t.Error("the receiver palette stops changed")
	}
}

// Every option of a Devices card has a visible hint, on every screen: no media query hides a hint or a caption.
func TestDevicesOptionsCarryVisibleHints(t *testing.T) {
	files := readAll(t)
	html, css := files["index.html"], files["css/airband.css"]
	i, j := strings.Index(html, `data-panel="devices"`), strings.Index(html, `data-panel="outputs"`)
	if i < 0 || j < i {
		t.Fatal("devices panel not found")
	}
	dev := html[i:j]
	for _, key := range []string{"dev.gain_help", "dev.ppm_hint", "dev.rate_hint", "dev.gain_db_hint", "dev.dwell_hint", "dev.hold_hint", "dev.bias_hint",
		"dev.iq_hint", "dev.calibrate_hint", "dev.remove_hint", "dev.use_hint", "dev.sn_open_hint", "dev.addr_hint", "dev.test_text"} {
		if !strings.Contains(dev, key) {
			t.Errorf("the Devices tab does not show %s", key)
		}
	}
	// a switch is an .opt with its hint under it
	for _, id := range []string{`:id="'bt-' + c.id"`, `:id="'iq-' + c.id"`} {
		k := strings.Index(dev, id)
		if k < 0 {
			t.Fatalf("no switch %s", id)
		}
		block := dev[strings.LastIndex(dev[:k], `<div class="opt"`):]
		block = block[:strings.Index(block, "</div>")]
		if !strings.Contains(block, `class="hint"`) {
			t.Errorf("switch %s has no hint: %s", id, block)
		}
	}
	// never hidden by a media query
	for _, m := range cssMediaBlocks(css) {
		for _, line := range strings.Split(m, "\n") {
			for _, bad := range []string{".hint", ".opt", ".cap", ".ch-help", ".wr-hint"} {
				if strings.Contains(line, bad) && strings.Contains(line, "display:none") {
					t.Errorf("a media query hides %s: %s", bad, strings.TrimSpace(line))
				}
			}
		}
	}
}

// cssMediaBlocks returns the text of every @media block of the stylesheet.
func cssMediaBlocks(css string) []string {
	var out []string
	for {
		i := strings.Index(css, "@media")
		if i < 0 {
			return out
		}
		j := strings.Index(css[i:], "{")
		if j < 0 {
			return out
		}
		depth, k := 0, i+j
		for ; k < len(css); k++ {
			if css[k] == '{' {
				depth++
			} else if css[k] == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		end := min(k+1, len(css))
		out = append(out, css[i:end])
		css = css[end:]
	}
}

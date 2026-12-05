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
  const win = { AB: { lsGet: store.get, lsSet: store.set, t: k => k, i18n: { lang: () => "pt" }, spectrum: { onFrame(fn) { win.pushFrame = fn; }, onReset() {}, poolFactor: () => 1 } },
    document: { readyState: "complete", getElementById: id => els[id] || null, addEventListener() {}, dispatchEvent: e => { events.push(e.detail); return true; } },
    CustomEvent: function (n, o) { this.type = n; this.detail = o.detail; }, devicePixelRatio: 1 };
  win.window = win;
  vm.createContext(win);
  vm.runInContext(fs.readFileSync(path.join(root, "js", "waterfall.js"), "utf8"), win);
  return { AB: win.AB, win, events, els, p: new win.AB.waterfall.Painter(els.wf, wfBandsCanvas) };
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

// 3. levels: automatic by default (nothing read from the browser any more: the configuration holds them, AB.levels); the
// manual range is set by the sliders, refused closer than 10 dB, and every change made here is announced to the saver
st = mem({ "ab-wf-range": "-110,-60", "ab-wf-level": "1" });
t = boot(st, canvas(400, 100));
const W = t.AB.waterfall;
let saves = 0;
W.onLevels(() => saves++);
out.ignoredStorage = [W.range(), W.levelControl()];
W.setLevelControl(true, true);
W.setRange(-110, -60, true);
out.loaded = [W.range(), W.levelControl(), saves];
out.refused = [W.setRange(-100, -95), W.range(), saves];
out.accepted = [W.setRange(-100, -60), W.range(), saves, st.m["ab-wf-range"]];
W.resetRange();
out.reset = [W.range(), saves];
t.events.length = 0;
W.setLevelControl(false);
out.off = [W.levelControl(), saves, t.events.length > 0 && t.events[t.events.length - 1].on === false];
// automatic: the colours follow the band's smoothed floor and move only by whole 3 dB steps
const frame = n => ({ centreHz: 118e6, spanHz: 2048000, noiseDb: n, floorDb: -120, stepDb: 0.5, bins: new Uint8Array(8) });
const key = W.keyOf(118e6, 2048000);
out.autoBefore = W.autoLevels(key);
t.win.pushFrame(frame(-100));
const a1 = W.autoLevels(key);
for (let i = 0; i < 30; i++) t.win.pushFrame(frame(-100 + (i % 2 ? 1.5 : -1.5))); // jitter of ±1.5 dB: no move
const a2 = W.autoLevels(key);
for (let i = 0; i < 60; i++) t.win.pushFrame(frame(-90));                          // a 10 dB gain step: it follows
const a3 = W.autoLevels(key);
out.auto = [a1.wf, a1.spec, JSON.stringify(a2) === JSON.stringify(a1), a3.wf.minDb > -99 && a3.wf.minDb <= -96]; // the base moved by whole 3 dB steps to within 3 dB of -90
out.index = [W.colorIndex(-95, { minDb: -95, maxDb: -45 }), W.colorIndex(-45, { minDb: -95, maxDb: -45 }), W.colorIndex(-70, { minDb: -80, maxDb: -60 })];
console.log(JSON.stringify(out));
`

func TestWaterfallBandsAndLevelControlRuntime(t *testing.T) {
	got := runNode(t, b7Script)
	expect(t, got, map[string]any{
		"defaults":       []any{false, false, map[string]any{"minDb": -95, "maxDb": -45}},
		"offDraws":       0,
		"savedBands":     "1",
		"draw":           []any{6, 2, true},
		"redrawn":        true,
		"outside":        0,
		"cleared":        []any{true, true, "0"},
		"ignoredStorage": []any{map[string]any{"minDb": -95, "maxDb": -45}, false},
		"loaded":         []any{map[string]any{"minDb": -110, "maxDb": -60}, true, 0},
		"refused":        []any{false, map[string]any{"minDb": -110, "maxDb": -60}, 0},
		"accepted":       []any{true, map[string]any{"minDb": -100, "maxDb": -60}, 1, "-110,-60"},
		"reset":          []any{map[string]any{"minDb": -95, "maxDb": -45}, 2},
		"off":            []any{false, 3, true},
		"autoBefore":     nil,
		"auto":           []any{map[string]any{"minDb": -106, "maxDb": -64}, map[string]any{"referenceDb": -20, "rangeDb": 100}, true, true},
		"index":          []any{0, 255, 128},
	})
}

// The markup: the overlay canvas sits over each panel's waterfall canvas in a wrapper that adds nothing to the layout, the level bar is hidden until its switch
// is on, and the two switches live in a Waterfall card of Settings with a hint each.
func TestWaterfallOptionsMarkup(t *testing.T) {
	files := readAll(t)
	html, css := files["index.html"], files["css/airband.css"]
	for _, want := range []string{`<div class="wf-stack">`, `<canvas class="bp-bands" aria-hidden="true"></canvas>`, `<div class="lvl lvl-spec" hidden>`,
		`<div class="lvl lvl-wf" hidden>`, `data-lvl="top"`, `data-lvl="range"`, `data-lvl="max"`, `data-lvl="min"`, `x-model="wfBands"`, `x-model="wfLevel"`, `data-i18n="set.wf_bands_hint"`,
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
	ui := files["js/levels.js"] // the plot kit's
	for _, want := range []string{"AB.levels = {", "AB.config.update(", "c.display = disp", "AB.app.onStatus(readLevels)"} {
		if !strings.Contains(ui, want) {
			t.Errorf("ui.js lacks %s", want)
		}
	}
	if !strings.Contains(files["js/spectrum.js"], "P.painter.drawBands(markers, win, S.markersVersion)") {
		t.Error("the spectrum loop does not feed the waterfall bands")
	}
	st := files["js/settings.js"]
	for _, want := range []string{"AB.waterfall.setBands(this.wfBands)", "AB.levels.setManual(this.wfLevel)"} {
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

package web

import (
	"strings"
	"testing"
)

// While the dongle is on another band, every panel keeps scrolling in real time by HOLDING its last real
// row at FULL brightness (nothing dimmed); the next real frames are cross-faded from the held row (no hard bright line); the live / "N s ago"
// indicator never flickers. The Channels form does not keep a finished save around.

const scanViewScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
let hook = null, now = 1000;
const win = { AB: { lsGet: () => null, lsSet() {}, t: (k, p) => k + (p ? JSON.stringify(p) : ""), i18n: { lang: () => "en" },
    spectrum: { onFrame(fn) { hook = fn; }, onReset() {}, view: {} }, viewWindow: (full) => full },
  document: { readyState: "complete", getElementById: () => null, addEventListener() {}, dispatchEvent: () => true },
  CustomEvent: function (n, o) { this.type = n; this.detail = o.detail; }, devicePixelRatio: 1 };
win.window = win;
vm.createContext(win);
vm.runInContext(fs.readFileSync(path.join(root, "js", "waterfall.js"), "utf8"), win);
const W = win.AB.waterfall;
W.setClock(() => now);
function frame(centre, v) { return { bins: new Uint8Array(64).fill(v), centreHz: centre, spanHz: 2048000, floorDb: -120, stepDb: 0.5 }; }
const A = 118000000, KA = "118000/2048";
const out = {};
W.setScanning(true);

// a dwell on A: 100 ms between frames
for (let i = 0; i < 4; i++) { now += 100; hook(frame(A, 40 + i)); }
const hist = () => W.band(KA).hist;
const base = hist().len;
now += 150;                                                                         // a short gap is not a hold
W.advance();
out.shortGap = [W.hold(KA), hist().len - base];

// the dongle is elsewhere for 5 s: the last row repeats at the band's own pace (~100 ms), 60 animation frames a second
let lastHeldAt = 0;
for (let i = 0; i < 300; i++) { now += 16; W.advance(); if (hist().at(0).held) lastHeldAt = now; }
const rows = hist().len - base, h = W.hold(KA);
out.pace = [rows >= 40 && rows <= 60, h && h.ageMs > 4900 && h.ageMs < 5300, lastHeldAt > now - 200];
// full brightness: the held rows are the last row itself, and map to exactly the same colours (nothing dimmed)
out.heldRow = [hist().at(0).held, hist().at(0).bins[0], hist().at(0).centreHz];
const table = W.colorTable("receiver"), v = { startHz: A - 1024000, endHz: A + 1024000 };
const real = { bins: new Uint8Array(64).fill(250), centreHz: A, spanHz: 2048000, floorDb: -120, stepDb: 0.5 };
const c1 = new Uint32Array(200), c2 = new Uint32Array(200);
W.rowColors(real, v, 200, table, W.DEFAULT_RANGE, c1);
W.rowColors(Object.assign({ held: true }, real), v, 200, table, W.DEFAULT_RANGE, c2);
out.sameColours = [c1.every((c, i) => c === c2[i]), c1[100] >>> 0, table[255] >>> 0];

// the scan comes back: the first rows are a cross-fade from the held row (43) to the new frame (99): 51, 59 ... 91, then 99
const n0 = hist().len;
for (let i = 0; i < 8; i++) { now += 66; hook(frame(A, 99)); }
const seq = [];
for (let a = 7; a >= 0; a--) seq.push(hist().at(a).bins[0]);
out.fade = [seq, hist().len - n0, hist().at(0).held, W.hold(KA)];
// the spectrum's frame is the real one (not the mix)
out.lastIsReal = W.band(KA).last.bins[0];
// a second visit without a hold (frames keep coming) is never mixed
now += 66; hook(frame(A, 10));
out.noFade = hist().at(0).bins[0];

// the indicator: live while frames come; away: written once, then refreshed at most once a second
const st = {};
now += 66; hook(frame(A, 10));
W.indicator(st, KA, now);
out.live = [st.live, st.text, st.changed];
const texts = [];
let changes = 0;
for (let i = 0; i < 300; i++) {                                                     // 4.8 s at 60 Hz
  now += 16;
  W.indicator(st, KA, now);
  if (st.changed) changes++;
  if (texts[texts.length - 1] !== st.text) texts.push(st.text);
}
out.away = [st.live, changes <= 6, texts.length <= 6, texts.slice(0, 3)];
now += 16; hook(frame(A, 10)); W.indicator(st, KA, now);
out.backLive = [st.live, st.text, st.changed];

// a fixed dongle that goes silent is not animated (nothing invented) and has no hold
W.setScanning(false);
const before2 = hist().len;
now += 5000; W.advance();
out.fixed = [W.hold(KA), hist().len - before2];
console.log(JSON.stringify(out));
`

func TestHeldBandKeepsScrollingAtFullBrightnessAndFadesBackIn(t *testing.T) {
	got := runNode(t, scanViewScript)
	expect(t, got, map[string]any{
		"shortGap":    []any{nil, 0},
		"pace":        []any{true, true, true},
		"heldRow":     []any{true, 43, 118000000},
		"sameColours": []any{true, 4294967295, 4294967295},
		"fade":        []any{[]any{51, 59, 67, 75, 83, 91, 99, 99}, 8, false, nil},
		"lastIsReal":  99,
		"noFade":      10,
		"live":        []any{true, "", true},
		"away":        []any{false, true, true, []any{"", `panel.ago_s{"s":"1.5"}`, `panel.ago_s{"s":"2.5"}`}},
		"backLive":    []any{true, "", true},
		"fixed":       []any{nil, 0},
	})
}

// The channels form no longer asks the spectrum to show a band (every band has its panel).
const channelsFormScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const comps = {}, tabHooks = [], calls = [];
let alpineInit = null;
const win = { AB: { lsGet: () => null, lsSet() {}, t: (k, p) => p ? k + JSON.stringify(p) : k, i18n: { lang: () => "pt" },
    app: { onStatus() {}, onTab(fn) { tabHooks.push(fn); }, show(n) { calls.push("show:" + n); } }, events: { on() {} },
    mixer: { setListening(id, on) { calls.push("listen:" + id); } }, api: { get: () => Promise.resolve({ items: [] }) } },
  document: { readyState: "complete", addEventListener(n, fn) { if (n === "alpine:init") alpineInit = fn; }, getElementById: () => null },
  setTimeout: () => 0, setInterval: () => 0 };
win.window = win;
vm.createContext(win);
for (const f of ["freq.js", "channels.js"]) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win);
win.Alpine = { data(n, fn) { comps[n] = fn; }, magic() {}, store() {} };
alpineInit();
const saved = { id: "novo", label: "Novo", freq_hz: 124500000 };
win.AB.channels.save = () => Promise.resolve(saved);
win.AB.channels.get = id => id === "novo" ? saved : null;
const tab = comps.abChannelsTab();
tab.$store = { app: { i18n: 0 } };
tab.$refs = {};
tab.init();
if (tab.open) throw new Error("the form must start hidden");
const tick = () => new Promise(r => setTimeout(r, 0));
(async () => {
  const out = {};
  // "Add and listen": the view goes to the spectrum; the form is clean, with no "Saved" line left for when the tab is opened again
  tab.f.freq = "124,5";
  tab.submit(true);
  await tick();
  out.addAndListen = [tab.msg, tab.err, tab.editing, tab.title, calls.filter(c => c !== "").join(",")];
  // "Save" while editing stays on the tab and says so; leaving the tab clears the line, coming back shows a clean "New channel"
  calls.length = 0;
  tab.editing = "novo";
  tab.submit(false);
  await tick();
  out.saveStays = [tab.msg !== "", tab.editing, calls.join(","), tab.open];
  tabHooks.forEach(h => h("listen"));
  tabHooks.forEach(h => h("channels"));
  out.afterLeaving = [tab.msg, tab.err, tab.editing, tab.title];
  calls.length = 0;
  tab.edit("novo");
  out.edit = [tab.editing, calls.join(","), tab.open];
  tab.close();
  tab.newChannel();
  out.added = [tab.open, tab.editing];
  tab.close();
  out.closed = tab.open;
  console.log(JSON.stringify(out));
})();
`

func TestChannelsFormIsCleanAfterSaveAndViewSwitch_Regression2026(t *testing.T) {
	got := runNode(t, channelsFormScript)
	expect(t, got, map[string]any{
		"addAndListen": []any{"", "", nil, "edit.title_new", "listen:novo,show:listen"},
		"saveStays":    []any{true, nil, "", false},
		"afterLeaving": []any{"", "", nil, "edit.title_new"},
		"edit":         []any{"novo", "", true},
		"added":        []any{true, nil},
		"closed":       false,
	})
}

// The spectrum draws the last real trace at normal brightness: no dimming, no "last seen" note.
func TestSpectrumNeverDimsTheTrace(t *testing.T) {
	spec := readAll(t)["js/spectrum.js"]
	for _, bad := range []string{"globalAlpha = 0.5", "st.note", "heldNote"} {
		if strings.Contains(spec, bad) {
			t.Errorf("spectrum.js still dims or annotates the held trace: %s", bad)
		}
	}
}

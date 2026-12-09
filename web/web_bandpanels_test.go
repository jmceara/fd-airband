package web

import "testing"

// the real spectrum.js + waterfall.js + plotview.js in a stub page. Frames go to the panel of their band, a panel appears for every
// scan band (lowest first) and a single fixed band has one headerless panel, the layout shrinks with three or more panels, a left click only shows
// information (never opens the channel form), a right click opens a menu that adds a channel, and a touch pointer has no add at all.

const bandPanelsScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const calls = [];
let rafFn = null, coarse = false, now = 1000;
const ctx = new Proxy({}, { get: (t, k) => k === "createLinearGradient" ? () => ({ addColorStop() {} })
  : k === "createImageData" ? (w, h) => ({ data: new Uint8ClampedArray(w * h * 4) }) : () => {}, set: () => true });
function classList() {
  const set = new Set();
  return { set, add: c => set.add(c), remove: c => set.delete(c), contains: c => set.has(c), toggle(c, on) { if (on === undefined) on = !set.has(c); on ? set.add(c) : set.delete(c); return on; } };
}
function El(name, w, h) {
  const e = { name, children: [], listeners: {}, attrs: {}, dataset: {}, hidden: false, textContent: "", clientWidth: w == null ? 400 : w, clientHeight: h == null ? 100 : h,
    width: 0, height: 0, classList: classList(), subs: {}, parentNode: null,
    style: { props: {}, setProperty(k, v) { this.props[k] = v; } },
    addEventListener(n, fn) { (e.listeners[n] = e.listeners[n] || []).push(fn); },
    setAttribute(k, v) { e.attrs[k] = v; }, getAttribute: k => e.attrs[k],
    appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); e.children.push(c); c.parentNode = e; return c; },
    removeChild(c) { e.children = e.children.filter(x => x !== c); c.parentNode = null; return c; },
    querySelector(sel) { return e.subs[sel] || (e.subs[sel] = El(sel, sel.indexOf("bp-") >= 0 && sel !== ".bp-title" ? 400 : 100, 100)); },
    querySelectorAll: () => [], contains: () => false, focus() {}, setPointerCapture() {},
    getBoundingClientRect: () => ({ left: 0, top: 300, width: e.clientWidth, height: e.clientHeight }), getContext: () => ctx,
    fire(n, ev) { ev = Object.assign({ type: n, preventDefault() { this.defaultPrevented = true; }, defaultPrevented: false }, ev); (e.listeners[n] || []).forEach(fn => fn(ev)); return ev; } };
  return e;
}
const els = { panels: El("panels", 400, 600), tip: El("tip"), specMenu: El("specMenu"), specWrap: El("specWrap", 400, 900), devSeg: El("devSeg"), bandTabs: El("bandTabs") };
els.specMenu.hidden = true;
els.bandPanelTpl = { content: { firstElementChild: { cloneNode: () => El("panel") } } };
const docListeners = {};
let statusHook = null;
const app = { onTab() {}, onStatus(fn) { statusHook = fn; }, signedIn: () => true, tab: () => "listen", advanced: () => false, show(n) { calls.push("show:" + n); } };
const AB = { lsGet: () => null, lsSet() {}, t: (k, p) => k + (p ? JSON.stringify(p) : ""), i18n: { lang: () => "en", apply() {} }, app,
  api: { get: () => Promise.resolve({ items: [] }), wsUrl: p => p }, events: null };
const sockets = [];
const win = { AB, devicePixelRatio: 1, WebSocket: function (u) { sockets.push(u); this.readyState = 1; this.send = () => {}; this.close = () => {}; }, innerHeight: 1080, pageYOffset: 0,
  matchMedia: q => ({ matches: coarse && q.indexOf("coarse") >= 0 }),
  requestAnimationFrame: fn => { rafFn = fn; return 1; }, cancelAnimationFrame() {}, setTimeout: () => 0, clearTimeout() {},
  addEventListener() {}, CustomEvent: function (n, o) { this.type = n; this.detail = o && o.detail; },
  document: { readyState: "complete", hidden: false, getElementById: id => els[id] || null, createElement: n => El(n), createTextNode: t => ({ textContent: t }),
    addEventListener(n, fn) { (docListeners[n] = docListeners[n] || []).push(fn); }, dispatchEvent: () => true } };
win.window = win;
vm.createContext(win);
for (const f of ["plotview.js", "spectrum.js", "waterfall.js", "plothost.js"]) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win);
const SP = win.AB.spectrum, W = win.AB.waterfall;
W.setClock(() => now);

function buf(centre, v, seq) {
  const b = new ArrayBuffer(40 + 256), dv = new DataView(b);
  dv.setUint8(0, 1); dv.setUint8(1, 1); dv.setUint16(2, 0, true); dv.setUint32(4, seq || 0, true);
  dv.setFloat64(8, centre, true); dv.setFloat64(16, 2048000, true); dv.setUint32(24, 256, true);
  dv.setFloat32(28, -120, true); dv.setFloat32(32, 0.5, true); dv.setFloat32(36, -100, true);
  new Uint8Array(b, 40, 256).fill(v);
  return b;
}
const A = 118000000, B = 124000000, C = 131000000, D = 136000000;
const out = {};
const step = () => { now += 16; rafFn && 0; SP.step(now); };

// 1. a fixed dongle: one panel, no header (the look of the design)
statusHook({ engine: { devices: [{ id: "d1", state: "running", mode: "fixed", centre_hz: 118000000, sample_rate: 2048000 }], channels: [] } });
SP.feed(buf(A, 30, 1));
step();
out.fixed = [SP.panels().length, SP.panels()[0].root.classList.contains("single"), SP.panels()[0].key, els.panels.children.length];
out.fixedSize = [els.panels.style.props["--spec-h"], els.panels.style.props["--wf-h"]];
out.fixedTabs = els.bandTabs.hidden;
// the operator's own waterfall height (the corner grip) wins over the default, within its limits; 0 = the default again
let heightSaved = 0;
SP.onWaterfallHeight((px) => { heightSaved = px; });
SP.setWaterfallHeight(400);
const h1 = els.panels.style.props["--wf-h"];
SP.setWaterfallHeight(5000);
const h2 = els.panels.style.props["--wf-h"];
SP.setWaterfallHeight(0);
out.resized = [h1, h2, els.panels.style.props["--wf-h"], heightSaved, SP.waterfallHeight()];

// 2. the dongle scans: one panel per band, lowest first, each with the frames of its own band only
statusHook({ engine: { devices: [{ id: "d1", state: "running", mode: "scan" }], channels: [] } });
SP.feed(buf(C, 77, 2)); SP.feed(buf(B, 55, 3));
step();
const ps = () => SP.panels();
out.socket = sockets.length ? sockets[0] : null;
out.panels = [ps().length, ps().map(p => p.key), ps().map(p => p.root.classList.contains("single"))];
const last = k => W.band(k).last;
out.routed = ps().map(p => [last(p.key).centreHz, last(p.key).bins[0]]);
SP.feed(buf(C, 90, 4));
step();
out.routedAgain = ps().map(p => last(p.key).bins[0]);       // only C moved
// one band at a time: the selected one is shown and drawn, the others are hidden (their history is kept)
out.shown = [SP.selected(), ps().map(p => p.root.classList.contains("off")), ps().filter(p => p.frame).map(p => p.key)];

// 3. the panel shown takes the screen height (1080 - 240 = 840: a third for the spectrum, the rest for the waterfall)
SP.feed(buf(D, 20, 5));
step();
out.size = [ps().length, els.panels.style.props["--spec-h"], els.panels.style.props["--wf-h"]];


// 4. the left click only shows information; the right click opens the menu (calibrate, add); the menu adds
const P = ps()[0], tr = P.trace;
const ptr = (type, extra) => tr.fire(type, Object.assign({ button: 0, pointerId: 1, clientX: 200, clientY: 350 }, extra));
ptr("pointerdown"); ptr("pointerup");
out.leftClick = [calls.slice(), win.AB.channelDraft === undefined, els.specMenu.hidden, els.tip.style.display, els.tip.classList.contains("pinned")];
const ev = tr.fire("contextmenu", { clientX: 200, clientY: 350 });
const btns = els.specMenu.children;
out.rightClick = [ev.defaultPrevented, els.specMenu.hidden, btns.length, btns[btns.length - 1].textContent.indexOf("spec.menu_add") === 0, calls.slice()];
// the calibrate item (before "add") closes the menu and opens no form: the calibration bar listens for its document event
btns[0].listeners.click[0]();
out.calibrate = [btns[0].textContent === "spec.menu_calibrate", els.specMenu.hidden, win.AB.channelDraft === undefined, calls.slice()];
btns[btns.length - 1].listeners.click[0]();
const dr = win.AB.channelDraft;
out.menuAdds = [calls.slice(), dr.hz % 25000 === 0, dr.hz > 116000000 && dr.hz < 120000000, dr.channel, els.specMenu.hidden];

// 5. a touch device: the tap is information, there is no menu and nothing to add
coarse = true;
calls.length = 0; win.AB.channelDraft = undefined; els.specMenu.hidden = true;
ptr("pointerdown"); ptr("pointerup");
const evT = tr.fire("contextmenu", { clientX: 200, clientY: 350 });
out.touch = [SP.touchOnly(), evT.defaultPrevented, els.specMenu.hidden, calls.slice(), win.AB.channelDraft === undefined, els.tip.classList.contains("pinned")];
coarse = false;

// 6. a band that goes away takes its panel with it; another device clears everything
now += 700000;
SP.feed(buf(A, 30, 9));
step();
out.pruned = [ps().length, ps()[0].key];
console.log(JSON.stringify(out));
`

func TestBandPanelsRouteFramesAndHandleClicks(t *testing.T) {
	got := runNode(t, bandPanelsScript)
	expect(t, got, map[string]any{
		"fixed":       []any{1, true, "118000/2048", 1},
		"fixedSize":   []any{"294px", "280px"},
		"resized":     []any{"400px", "1400px", "280px", 0, 0},
		"fixedTabs":   true,
		"socket":      "ws/spectrum?device=d1&width=448&fps=15",
		"panels":      []any{3, []any{"118000/2048", "124000/2048", "131000/2048"}, []any{false, false, false}},
		"routed":      []any{[]any{118000000, 30}, []any{124000000, 55}, []any{131000000, 77}},
		"routedAgain": []any{30, 55, 90},
		"shown":       []any{"118000/2048", []any{false, true, true}, []any{"118000/2048"}},
		"size":        []any{4, "294px", "280px"},
		"leftClick":   []any{[]any{}, true, true, "block", true},
		"rightClick":  []any{true, false, 2, true, []any{}},
		"calibrate":   []any{true, true, true, []any{}},
		"menuAdds":    []any{[]any{"show:channels"}, true, true, nil, true},
		"touch":       []any{true, false, true, []any{}, true, true},
		"pruned":      []any{1, "118000/2048"},
	})
	_ = got
}

package web

import (
	"encoding/base64"
	"encoding/json"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jmceara/fd-airband/audio"
)

// materialise writes the embedded UI to a temp dir (node reads files, not an embed.FS) and returns it.
func materialise(t *testing.T) string {
	t.Helper()
	root := testtmp.Dir(t)
	for p, s := range readAll(t) {
		f := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runNode runs script with the materialised UI dir and extra args; the script prints one JSON object.
func runNode(t *testing.T, script string, args ...string) map[string]json.RawMessage {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; the runtime check needs it")
	}
	f := filepath.Join(testtmp.Dir(t), "check.js")
	if err := os.WriteFile(f, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, append([]string{f, materialise(t)}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("bad output %q: %v", out, err)
	}
	return got
}

// expect decodes got[key] into a value of the type of want and compares them as JSON.
func expect(t *testing.T, got map[string]json.RawMessage, want map[string]any) {
	t.Helper()
	for k, w := range want {
		wb, _ := json.Marshal(w)
		var a, b any
		_ = json.Unmarshal(wb, &b)
		if err := json.Unmarshal(got[k], &a); err != nil {
			t.Errorf("%s: missing or invalid (%s)", k, got[k])
			continue
		}
		ab, _ := json.Marshal(a)
		bb, _ := json.Marshal(b)
		if string(ab) != string(bb) {
			t.Errorf("%s = %s, want %s", k, ab, bb)
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// Alpine

// TestVendoredAssetsHaveLicenseHeader: the vendored Alpine.js keeps its MIT banner (the host's guard only walks the
// host's static folder) and is listed in THIRD_PARTY_NOTICES.md.
func TestVendoredAssetsHaveLicenseHeader(t *testing.T) {
	n := 0
	for p, s := range readAll(t) {
		if !strings.HasPrefix(p, "third_party/") {
			continue
		}
		n++
		head := strings.ToLower(s[:min(4096, len(s))])
		ok := false
		for _, w := range []string{"copyright", "licence", "license", "(c)", "©"} {
			ok = ok || strings.Contains(head, w)
		}
		if !ok {
			t.Errorf("%s has no copyright or licence notice in its first 4 KB", p)
		}
	}
	if n == 0 {
		t.Fatal("no vendored file found")
	}
	b, err := os.ReadFile("../THIRD_PARTY_NOTICES.md")
	if err != nil {
		t.Skipf("THIRD_PARTY_NOTICES.md is not reachable: %v", err)
	}
	if !strings.Contains(string(b), "web/third_party/alpine.min.js") {
		t.Error("THIRD_PARTY_NOTICES.md does not list web/third_party/alpine.min.js")
	}
}

// TestAlpineWiring: Alpine is loaded last (after every module that registers a component on alpine:init), HTMX is not
// used, and the page has no inline script (the CSP forbids it).
func TestAlpineWiring(t *testing.T) {
	html := readAll(t)["index.html"]
	scripts := regexp.MustCompile(`<script\s+src="([^"]+)"([^>]*)>`).FindAllStringSubmatch(html, -1)
	if len(scripts) < 8 {
		t.Fatalf("only %d scripts found", len(scripts))
	}
	last := scripts[len(scripts)-1]
	if last[1] != "third_party/alpine.min.js" || !strings.Contains(last[2], "defer") {
		t.Errorf("the last script is %q%s; Alpine must load last, deferred", last[1], last[2])
	}
	if regexp.MustCompile(`(?i)htmx|hx-(get|post|swap|target|trigger)`).MatchString(html) {
		t.Error("index.html uses HTMX; the airband UI does not")
	}
	if regexp.MustCompile(`<script(\s[^>]*)?>\s*[^<\s]`).MatchString(html) {
		t.Error("index.html has an inline script")
	}
	for _, s := range scripts {
		if strings.HasPrefix(s[1], "js/") && s[1] != "js/i18n.js" && !strings.Contains(s[2], "defer") {
			t.Errorf("%s is not deferred", s[1])
		}
	}
}

// TestCSPAllowsAlpineButNotInlineScript: Alpine compiles expressions with new Function, so script-src has
// 'unsafe-eval' (and nothing else beyond 'self'): no inline script, no third-party host.
func TestCSPAllowsAlpineButNotInlineScript(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	var script string
	for _, d := range strings.Split(csp, ";") {
		if d = strings.TrimSpace(d); strings.HasPrefix(d, "script-src ") {
			script = d
		}
	}
	if script != "script-src 'self' 'unsafe-eval'" {
		t.Errorf("script-src = %q", script)
	}
	if !strings.Contains(csp, "worker-src 'self'") || !strings.Contains(csp, "connect-src 'self' ws: wss:") {
		t.Errorf("the audio worklet and the WebSockets must stay allowed: %s", csp)
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// frequency grammar: the browser parser against the table the Go parser is tested with

const freqScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2], cases = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const win = { AB: { i18n: { lang: () => "pt" } } };
win.window = win;
vm.createContext(win);
vm.runInContext(fs.readFileSync(path.join(root, "js", "freq.js"), "utf8"), win);
const F = win.AB.freq;
const bad = [];
for (const c of cases.parse) {
  const r = F.parse(c.in);
  if (r.err || r.hz !== c.hz || r.d833 !== c.d833 || r.spacing !== c.spacing) bad.push(["parse", c.in, r]);
}
for (const c of cases.errors) { const r = F.parse(c.in); if (r.err !== c.err) bad.push(["error", c.in, r]); }
for (const c of cases.designator833) { if (F.designator833(c.hz) !== c.designator) bad.push(["designator", c.hz, F.designator833(c.hz)]); }
for (const c of cases.format) { if (F.format(c.hz, c.spacing) !== c.out) bad.push(["format", c.hz, F.format(c.hz, c.spacing)]); }
for (const c of cases.airband) { if (F.inAirband(c.hz) !== c.in) bad.push(["airband", c.hz]); }
const out = { bad, n: cases.parse.length + cases.errors.length + cases.designator833.length + cases.format.length + cases.airband.length };
// the reference error text: a bare MHz value that is on neither grid
out.grid = ["118.12", "118,120", "118.1", "118.125", "118.005", "145,5", "abc", "118120k", "118120000"].map(x => F.gridProblem(x));
out.mhz = [F.mhz(118050000, 3), F.mhz(118008333, 4)];
// a typical typing session never throws
let thrown = null;
try { for (const t of ["", " ", "1", "11", "118", "118,", "118,1", "118,10", "118,100 m", "118,100 mhzz", "9".repeat(40), "0,0000000001"]) F.parse(t); } catch (e) { thrown = String(e); }
out.thrown = thrown;
console.log(JSON.stringify(out));
`

func TestFreqParserMatchesGo(t *testing.T) {
	got := runNode(t, freqScript, "../freq/testdata/cases.json")
	var bad []any
	_ = json.Unmarshal(got["bad"], &bad)
	if len(bad) != 0 {
		t.Errorf("the browser parser disagrees with the shared cases: %v", bad)
	}
	var n int
	_ = json.Unmarshal(got["n"], &n)
	if n < 50 {
		t.Errorf("only %d shared cases ran", n)
	}
	expect(t, got, map[string]any{
		"grid":   []bool{true, true, false, false, false, false, false, false, false},
		"mhz":    []string{"118,050", "118,0083"},
		"thrown": nil,
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// channels: ids, the draft <-> channel mapping, "last heard"

const channelsScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const win = { AB: { lsGet: () => null, lsSet() {}, t: (k, p) => p ? k + JSON.stringify(p) : k, i18n: { lang: () => "pt" },
    app: { onStatus() {}, onTab() {} }, events: { on() {} }, mixer: {}, api: {} },
  document: { readyState: "complete", addEventListener() {} } };
win.window = win;
vm.createContext(win);
for (const f of ["freq.js", "channels.js"]) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win);
const C = win.AB.channels;
const base = { freq: "118,1", name: "", prio: false, mode: "am", sq: "auto", sqLevel: "", bw: "auto", bwCustom: 0, notch: "auto", nr: "light", nb: false, limiter: true, eq: false };
const out = {};
out.slug = [C.slugId("SBSP Torre", 118050000, []), C.slugId("Controle São Paulo", 1, []), C.slugId("", 118100000, []),
  C.slugId("SBSP Torre", 1, ["sbsp-torre"]), C.slugId("SBSP Torre", 1, ["sbsp-torre", "sbsp-torre-2"]), C.slugId("!!!", 121500000, []),
  C.slugId("x".repeat(80), 1, []).length];
out.slugValid = ["SBSP Torre", "ÁÉÍ 1", "", "  ", "a_b-c", "Emergência 121.5"].every(n => /^[a-z0-9][a-z0-9_-]{0,31}$/.test(C.slugId(n, 121500000, [])));
// defaults write no "advanced" at all (absent means automatic)
const a = C.buildChannel(base, null, []);
out.plain = a;
const b = C.buildChannel(Object.assign({}, base, { freq: "118.005", name: "Torre 8,33", prio: true, mode: "nfm", sq: "level", sqLevel: "-40" }), null, []);
out.d833 = [b.freq_hz, b.spacing, b.mode, b.priority, b.squelch, b.id];
out.sqIgnored = C.buildChannel(Object.assign({}, base, { sq: "auto", sqLevel: "12" }), null, []).squelch;
const adv = C.buildChannel(Object.assign({}, base, { mode: "sync", bw: "8000", nr: "strong", notch: "off", nb: true, limiter: false, eq: true }), null, []);
out.adv = [adv.mode, adv.advanced];
out.badFreq = [C.buildChannel(Object.assign({}, base, { freq: "abc" }), null, []), C.buildChannel(Object.assign({}, base, { freq: "0" }), null, [])];
// editing keeps the id, the enabled flag and an unchanged non-default spacing
const edited = C.buildChannel(Object.assign({}, base, { freq: "118,1", name: "Ed" }), { id: "keep", freq_hz: 118100000, spacing: "12.5k", enabled: false }, ["keep"]);
out.edited = [edited.id, edited.spacing, edited.enabled, edited.label];
// the inverse mapping
const ch = { id: "x", label: "Torre", freq_hz: 118050000, mode: "am", priority: true, squelch: { mode: "snr", level_db: 9 }, advanced: { bandwidth_hz: 12000, nr: "off", sync_am: true } };
const dr = C.draftOf(ch);
out.draft = [dr.freq, dr.name, dr.prio, dr.mode, dr.sq, dr.sqLevel, dr.bw, dr.bwCustom, dr.nr, dr.limiter];
const back = C.buildChannel(dr, ch, ["x"]);
out.roundTrip = [back.advanced.bandwidth_hz, back.advanced.nr, back.advanced.sync_am, back.squelch.level_db, back.freq_hz];
out.draft833 = C.draftOf({ id: "y", label: "", freq_hz: 118008333, spacing: "8.33k", mode: "am", squelch: { mode: "auto" } }).freq;
out.draftNfm = C.draftOf({ id: "z", freq_hz: 121500000, mode: "nfm", squelch: { mode: "auto" } }).mode;
const now = 1000000;
out.rel = [C.relTime(0, now), C.relTime(now - 2000, now), C.relTime(now - 30000, now), C.relTime(now - 5 * 60000, now), C.relTime(now - 3 * 3600000, now), C.relTime(now - 2 * 86400000, now)];
// the lists: frequency, then name (case ignored), then id; a repeated frequency names the others
const mk = (id, hz, label) => ({ id, freq_hz: hz, label });
const unsorted = [mk("z", 134000000, "Centro 3"), mk("b2", 118000000, "torre"), mk("a1", 118000000, "Torre"), mk("c", 118000000, "Apron"),
  mk("d", 121500000, ""), mk("a0", 118000000, "Torre"), mk("e", 119000000, "Ground")];
out.sorted = C.sortChannels(unsorted).map(c => c.id);
out.unsortedKept = unsorted.map(c => c.id);
out.dup = [C.dupNames(unsorted, 118000000, "c"), C.dupNames(unsorted, 134000000, "z"), C.dupNames(unsorted, 121500000, "x")];
console.log(JSON.stringify(out));
`

func TestChannelsRuntime(t *testing.T) {
	got := runNode(t, channelsScript)
	var plain map[string]any
	_ = json.Unmarshal(got["plain"], &plain)
	if _, has := plain["advanced"]; has {
		t.Errorf("default settings must not write advanced: %v", plain)
	}
	expect(t, got, map[string]any{
		"slug":      []any{"sbsp-torre", "controle-sao-paulo", "f118100", "sbsp-torre-2", "sbsp-torre-3", "f121500", 28},
		"slugValid": true,
		"plain": map[string]any{"id": "f118100", "label": "118,100 MHz", "freq_hz": 118100000, "spacing": "25k", "mode": "am",
			"priority": false, "enabled": true, "squelch": map[string]any{"mode": "auto"}},
		"d833":      []any{118000000, "8.33k", "nfm", true, map[string]any{"mode": "level", "level_db": -40}, "torre-8-33"},
		"sqIgnored": map[string]any{"mode": "auto"},
		"adv": []any{"am", map[string]any{"bandwidth_hz": 8000, "sync_am": true, "notch": "off", "nr": "strong", "nb": true,
			"limiter": false, "eq": true}},
		"badFreq":   []any{nil, nil},
		"edited":    []any{"keep", "12.5k", false, "Ed"},
		"draft":     []any{"118,050", "Torre", true, "sync", "snr", "9", "custom", 12000, "off", true},
		"roundTrip": []any{12000, "off", true, 9, 118050000},
		"draft833":  "118.010",
		"draftNfm":  "nfm",
		"rel":       []any{"", "time.just_now", `time.ago_s{"n":30}`, `time.ago_min{"n":5}`, `time.ago_h{"n":3}`, `time.ago_d{"n":2}`},
		// 118.000: Apron, then the three "Torre" (case ignored, ties by id); then 119.000, 121.500, 134.000
		"sorted":       []any{"c", "a0", "a1", "b2", "e", "d", "z"},
		"unsortedKept": []any{"z", "b2", "a1", "c", "d", "a0", "e"},
		"dup":          []any{"torre, Torre, Torre", "", "d"},
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// the browser mixer's audio core against the Go encoder

// the ws/audio header constants (output/ws_audio.go)
const (
	codecADPCM = 1
	codecPCM16 = 2
	flagOpen   = 1
	flagFirst  = 2
)

// liveFrame builds one ws/audio frame the way output.LiveHub does.
func liveFrame(idx uint16, seq uint32, rate int, codec byte, flags byte, st audio.ADPCMState, payload []byte) []byte {
	f := make([]byte, 16, 16+len(payload))
	f[0], f[1] = 1, codec
	f[2], f[3] = byte(idx), byte(idx>>8)
	f[4], f[5], f[6], f[7] = byte(seq), byte(seq>>8), byte(seq>>16), byte(seq>>24)
	r := uint16(rate / 100)
	f[8], f[9] = byte(r), byte(r>>8)
	f[10] = flags
	p := uint16(st.Predictor)
	f[12], f[13], f[14] = byte(p), byte(p>>8), st.Index
	return append(f, payload...)
}

func pcm16Frame(idx uint16, seq uint32, rate int, flags byte, pcm []int16) []byte {
	b := make([]byte, 0, 2*len(pcm))
	for _, v := range pcm {
		b = append(b, byte(uint16(v)), byte(uint16(v)>>8))
	}
	return liveFrame(idx, seq, rate, codecPCM16, flags, audio.ADPCMState{}, b)
}

const audioScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2], data = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const win = {};
win.globalThis = win;
vm.createContext(win);
vm.runInContext(fs.readFileSync(path.join(root, "js", "audio-worklet.js"), "utf8"), win);
const A = win.ABAudioCore;
const buf = b64 => { const b = Buffer.from(b64, "base64"); return b.buffer.slice(b.byteOffset, b.byteOffset + b.length); };
const out = {};

// 1. the ADPCM decoder gives exactly the samples of the Go decoder, frame by frame, from the state in each header
out.adpcmExact = data.adpcm.frames.every((fr, i) => {
  const f = A.parseFrame(buf(fr));
  const s = A.decode(f);
  return f.rate === 8000 && f.n === data.adpcm.expect[i].length && s.every((v, k) => v === data.adpcm.expect[i][k] / 32768);
});
out.adpcmFrames = data.adpcm.frames.length;
const p0 = A.parseFrame(buf(data.adpcm.frames[0]));
out.header = [p0.codec, p0.idx, p0.seq, p0.rate, p0.open, p0.first, p0.n];

// 2. refuses what it cannot play
const good = Buffer.from(data.adpcm.frames[0], "base64");
const mut = (i, v) => { const c = Buffer.from(good); c[i] = v; return c.buffer.slice(c.byteOffset, c.byteOffset + c.length); };
out.refuse = [A.parseFrame(buf("AAEC")), A.parseFrame(mut(0, 2)), A.parseFrame(mut(1, 9)), A.parseFrame(null), A.parseFrame(new ArrayBuffer(8))];

// 3. a whole transmission through the core at the stream's own rate: the output is the decoded audio, in order
function run(core, blocks, n) {
  const L = [], R = [];
  for (let i = 0; i < blocks; i++) { const l = new Float32Array(n), r = new Float32Array(n); core.process(l, r); L.push(...l); R.push(...r); }
  return [L, R];
}
{
  const core = new A.Core(8000);
  core.handle({ t: "map", ch: { twr: 7 } });
  core.handle({ t: "master", gain: 1 });
  core.handle({ t: "set", id: "twr", gain: 1, pan: 0 });
  for (const fr of data.adpcm.frames) core.handle({ t: "frame", buf: buf(fr) });
  const want = [].concat(...data.adpcm.expect).map(v => v / 32768);
  const [L, R] = run(core, 40, 128);
  const skip = 128; // the first block ramps the gain up
  let maxErr = 0;
  for (let i = skip; i < want.length - 2; i++) maxErr = Math.max(maxErr, Math.abs(L[i] - want[i]), Math.abs(R[i] - want[i]));
  out.sameRate = maxErr < 1e-6;
  out.afterEnd = L.slice(want.length + 8).every(v => v === 0); // ran dry: silence, not a loop
  out.dropped = core.dropped;
}

// 4. resampling to the context rate: 8 kHz audio at 48 kHz lasts six times longer and keeps its shape
{
  const core = new A.Core(48000);
  core.handle({ t: "map", ch: { twr: 7 } });
  core.handle({ t: "master", gain: 1 });
  core.handle({ t: "set", id: "twr", gain: 1, pan: 0 });
  for (const fr of data.adpcm.frames) core.handle({ t: "frame", buf: buf(fr) });
  const [L] = run(core, 200, 128);
  const played = L.reduce((n, v, i) => (v !== 0 ? i + 1 : n), 0);
  const total = [].concat(...data.adpcm.expect).length;
  out.resampled = Math.abs(played - total * 6) < 40;
  const want = [].concat(...data.adpcm.expect).map(v => v / 32768);
  let e = 0; for (let i = 600; i < 6000; i++) { const k = i / 6, a = Math.floor(k), f = k - a; e = Math.max(e, Math.abs(L[i] - (want[a] * (1 - f) + want[a + 1] * f))); }
  out.resampleErr = e < 1e-3;
}

// 5. pan, solo/mute (gain 0), volume
function frameFor(idx) { const b = Buffer.from(data.dc[0], "base64"); b.writeUInt16LE(idx, 2); return b.buffer.slice(b.byteOffset, b.byteOffset + b.length); }
function feed(core, id, idx, frames) { for (let k = 0; k < frames; k++) core.handle({ t: "frame", buf: frameFor(idx) }); }
function level(core, id, set, blocks) {
  core.handle({ t: "master", gain: 1 });
  core.handle(Object.assign({ t: "set", id }, set));
  const [L, R] = run(core, blocks, 128);
  const l = L.slice(-64), r = R.slice(-64);
  return [l.reduce((a, b) => a + b, 0) / 64, r.reduce((a, b) => a + b, 0) / 64];
}
{
  const mk = () => { const c = new A.Core(8000); c.handle({ t: "map", ch: { a: 1, b: 2 } }); return c; };
  const r3 = v => Math.round(v * 1000) / 1000;
  let c = mk(); feed(c, "a", 1, 3);
  out.center = level(c, "a", { gain: 1, pan: 0 }, 6).map(r3);
  c = mk(); feed(c, "a", 1, 3);
  out.left = level(c, "a", { gain: 1, pan: -1 }, 6).map(r3);
  c = mk(); feed(c, "a", 1, 3);
  out.right = level(c, "a", { gain: 1, pan: 1 }, 6).map(r3);
  c = mk(); feed(c, "a", 1, 3);
  out.muted = level(c, "a", { gain: 0, pan: 0 }, 6);
  c = mk(); feed(c, "a", 1, 3);
  out.half = level(c, "a", { gain: 0.5, pan: 0 }, 6).map(r3);
}

// 6. priority ducking: while the priority channel plays, the other one is lowered by duckDb, then comes back
{
  const c = new A.Core(8000);
  c.handle({ t: "map", ch: { low: 1, hi: 2 } });
  c.handle({ t: "master", gain: 1 });
  c.handle({ t: "set", id: "low", gain: 1, pan: 0, prio: false });
  c.handle({ t: "set", id: "hi", gain: 0, pan: 0, prio: true }); // heard by the engine but muted here: it must still duck
  feed(c, "low", 1, 24);
  const level1 = () => { const [L] = run(c, 1, 128); return Math.abs(L[100]); };
  run(c, 4, 128);
  const before = level1();
  feed(c, "hi", 2, 20);
  run(c, 20, 128);
  const during = level1();
  out.duckDb = Math.round(20 * Math.log10(during / before) * 10) / 10;
  // the priority audio ends; after the hold and the release the other channel is back at full level
  for (let i = 0; i < 170; i++) { run(c, 1, 128); if (i % 2 === 0) feed(c, "low", 1, 1); }
  out.recovered = Math.abs(level1() - before) < 0.01;
}

// 7. a transmission starts only after the pre-buffer, and a ring that runs dry stops cleanly
{
  const c = new A.Core(8000);
  c.handle({ t: "map", ch: { a: 1 } });
  c.handle({ t: "master", gain: 1 });
  c.handle({ t: "set", id: "a", gain: 1, pan: 0 });
  feed(c, "a", 1, 1); // 400 samples = 50 ms < 80 ms pre-buffer
  out.prebuffering = run(c, 6, 128)[0].every(v => v === 0);
  feed(c, "a", 1, 2);
  out.started = run(c, 6, 128)[0].some(v => v !== 0);
  run(c, 60, 128);
  out.dry = run(c, 2, 128)[0].every(v => v === 0);
  // never more than the cap queued: a listener who falls behind skips audio instead of lagging
  feed(c, "a", 1, 40);
  out.capped = c.voices.a.queued() <= 8000 * A.MAX_QUEUE_S + 1;
}

// 8. PCM16 frames (audio.stream_codec "pcm16") play too
{
  const c = new A.Core(8000);
  c.handle({ t: "map", ch: { a: 1 } });
  c.handle({ t: "master", gain: 1 });
  c.handle({ t: "set", id: "a", gain: 1, pan: 0 });
  for (const fr of data.pcm) c.handle({ t: "frame", buf: buf(fr) });
  const [L] = run(c, 30, 128);
  out.pcm = Math.abs(L[600] - 8000 / 32768) < 1e-6;
}
// 9. frames of a channel nobody mapped are counted, not played
{
  const c = new A.Core(8000);
  c.handle({ t: "frame", buf: buf(data.pcm[0]) });
  out.unmapped = c.dropped;
}
console.log(JSON.stringify(out));
`

func TestAudioCoreRuntime(t *testing.T) {
	// 0.5 s of 440 Hz at 8 kHz, as the live hub encodes it: ADPCM frames of 400 samples, the codec state in each header
	const rate = 8000
	pcm := make([]int16, 4000)
	for i := range pcm {
		pcm[i] = int16(14000 * math.Sin(2*math.Pi*440*float64(i)/rate))
	}
	var enc audio.ADPCMEncoder
	var dec audio.ADPCMDecoder
	type adp struct {
		Frames []string  `json:"frames"`
		Expect [][]int16 `json:"expect"`
	}
	var a adp
	for i := 0; i < len(pcm); i += 400 {
		st := enc.State()
		payload := enc.Encode(nil, pcm[i:i+400])
		fl := byte(flagOpen)
		if i == 0 {
			fl |= flagFirst
		}
		a.Frames = append(a.Frames, base64.StdEncoding.EncodeToString(liveFrame(7, uint32(i/400), rate, codecADPCM, fl, st, payload)))
		dec.SetState(st)
		a.Expect = append(a.Expect, dec.Decode(nil, payload, 400))
	}
	// constant 0.5 (16384) for the pan/ducking checks: 400 samples per frame at 8 kHz
	dc := make([]int16, 400)
	for i := range dc {
		dc[i] = 16384
	}
	dcFrame := base64.StdEncoding.EncodeToString(pcm16Frame(1, 0, rate, byte(flagOpen), dc))
	ramp := make([]int16, 2400)
	for i := range ramp {
		ramp[i] = 8000
	}
	data := map[string]any{
		"adpcm": a,
		"dc":    []string{dcFrame, dcFrame, dcFrame, dcFrame},
		"pcm": []string{
			base64.StdEncoding.EncodeToString(pcm16Frame(1, 0, rate, byte(flagOpen|flagFirst), ramp)),
		},
	}
	f := filepath.Join(testtmp.Dir(t), "audio.json")
	b, _ := json.Marshal(data)
	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got := runNode(t, audioScript, f)
	expect(t, got, map[string]any{
		"adpcmExact": true, "adpcmFrames": 10,
		"header":   []any{1, 7, 0, 8000, true, true, 400},
		"refuse":   []any{nil, nil, nil, nil, nil},
		"sameRate": true, "afterEnd": true, "dropped": 0,
		"resampled": true, "resampleErr": true,
		"center": []any{0.5, 0.5}, "left": []any{0.5, 0}, "right": []any{0, 0.5}, "muted": []any{0, 0}, "half": []any{0.25, 0.25},
		"duckDb": -12.0, "recovered": true,
		"prebuffering": true, "started": true, "dry": true, "capped": true,
		"pcm": true, "unmapped": 1,
	})
}

// TestAudioWorkletFileIsSelfContained: the worklet scope has no window, AB or DOM, so the file must not name them.
func TestAudioWorkletFileIsSelfContained(t *testing.T) {
	s := stripComments(readAll(t)["js/audio-worklet.js"])
	for _, bad := range []string{"window", "document", "AB.", "localStorage", "fetch(", "WebSocket", "import "} {
		if strings.Contains(s, bad) {
			t.Errorf("js/audio-worklet.js uses %q, which does not exist in an AudioWorkletGlobalScope", bad)
		}
	}
	if !strings.Contains(s, `registerProcessor("ab-mixer"`) {
		t.Error("the processor is not registered as ab-mixer")
	}
	if !strings.Contains(readAll(t)["js/mixer.js"], `"ab-mixer"`) {
		t.Error("mixer.js does not create the ab-mixer node")
	}
}

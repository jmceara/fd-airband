package web

import (
	"encoding/json"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var locales = []string{"en", "pt", "es"}

// readAll returns every embedded file by path.
func readAll(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(FS(), p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func loadLocale(t *testing.T, lang string) map[string]string {
	t.Helper()
	b, err := fs.ReadFile(FS(), "locales/"+lang+".json")
	if err != nil {
		t.Fatalf("locale %s: %v", lang, err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("locale %s is not a flat JSON object of strings: %v", lang, err)
	}
	return m
}

func TestAssetsEmbedded(t *testing.T) {
	files := readAll(t)
	for _, p := range []string{"index.html", "css/airband.css", "js/i18n.js", "js/api.js", "js/freq.js", "js/app.js", "js/events.js", "js/plotview.js", "js/spectrum.js", "js/waterfall.js", "js/plothost.js", "js/levels.js",
		"js/audio-worklet.js", "js/mixer.js", "js/channels.js", "js/ui.js", "third_party/alpine.min.js",
		"fonts/Inter-latin.woff2", "fonts/JetBrainsMono-latin.woff2", "fonts/Inter-OFL.txt", "fonts/JetBrainsMono-OFL.txt",
		"locales/en.json", "locales/pt.json", "locales/es.json"} {
		if len(files[p]) == 0 {
			t.Errorf("%s is missing or empty in the embedded UI", p)
		}
	}
	// Everything index.html loads must be embedded.
	ref := regexp.MustCompile(`(?:src|href)="([^"#]+)"`)
	for _, m := range ref.FindAllStringSubmatch(files["index.html"], -1) {
		if _, ok := files[m[1]]; !ok {
			t.Errorf("index.html references %q, which is not embedded", m[1])
		}
	}
	// UTF-8 without BOM, LF only (see CONTRIBUTING.md, "Files"). Binary fonts and icons are exempt.
	for p, s := range files {
		if e := path.Ext(p); e == ".woff2" || e == ".ico" || e == ".png" {
			continue
		}
		if strings.HasPrefix(s, "ï»¿") {
			t.Errorf("%s starts with a BOM", p)
		}
		if strings.Contains(s, "\r") {
			t.Errorf("%s has CR line endings", p)
		}
	}
}

func TestHandlerServesAssets(t *testing.T) {
	h := Handler()
	for _, c := range []struct{ path, ctype string }{
		{"/", "text/html"},
		{"/index.html", ""}, // FileServer redirects to "./"
		{"/css/airband.css", "text/css"},
		{"/js/app.js", "text/javascript"},
		{"/locales/pt.json", "application/json"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if c.ctype == "" {
			if rec.Code != http.StatusMovedPermanently {
				t.Errorf("GET %s = %d, want a redirect", c.path, rec.Code)
			}
			continue
		}
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", c.path, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, c.ctype) {
			t.Errorf("GET %s content-type = %q, want %s", c.path, got, c.ctype)
		}
		if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s lacks the security headers", c.path)
		}
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown file = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / = %d, want 405", rec.Code)
	}
}

var (
	reBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reLineComment  = regexp.MustCompile(`(?m)(^|\s)//[^\n]*`)
	reHTMLComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// stripComments removes /* */, // and <!-- --> comments, so that prose in them is not mistaken for code.
func stripComments(s string) string {
	s = reBlockComment.ReplaceAllString(s, "")
	s = reLineComment.ReplaceAllString(s, "")
	return reHTMLComment.ReplaceAllString(s, "")
}

var rePlaceholder = regexp.MustCompile(`\{\w+\}`)

func placeholders(s string) string {
	p := rePlaceholder.FindAllString(s, -1)
	sort.Strings(p)
	return strings.Join(p, ",")
}

func TestLocalesAreConsistent(t *testing.T) {
	en := loadLocale(t, "en")
	if len(en) < 20 {
		t.Fatalf("en.json has only %d keys; the check would be vacuous", len(en))
	}
	for _, lang := range locales[1:] {
		m := loadLocale(t, lang)
		for k, v := range en {
			tr, ok := m[k]
			if !ok {
				t.Errorf("%s.json lacks key %q", lang, k)
				continue
			}
			if strings.TrimSpace(tr) == "" {
				t.Errorf("%s.json: %q is empty", lang, k)
			}
			if placeholders(v) != placeholders(tr) {
				t.Errorf("%s.json: %q has placeholders [%s], en has [%s]", lang, k, placeholders(tr), placeholders(v))
			}
		}
		for k := range m {
			if _, ok := en[k]; !ok {
				t.Errorf("%s.json has key %q that en.json lacks", lang, k)
			}
		}
	}
}

var (
	reDataI18n = regexp.MustCompile(`data-i18n(?:-aria|-title|-placeholder)?="([A-Za-z0-9_.]+)"`)
	reTCall    = regexp.MustCompile(`\bt\(\s*['"]([A-Za-z0-9_.]+)['"]\s*[,)]`)
	reLiteral  = regexp.MustCompile(`"([a-z]+\.[a-z0-9_]+)"`)
)

// TestI18nKeysMatchTheCode: every key the HTML and JS use exists in en.json, and every key in en.json is used.
// Keys picked through a ternary or a map still appear as quoted literals, so the unused check reads literals.
func TestI18nKeysMatchTheCode(t *testing.T) {
	en := loadLocale(t, "en")
	files := readAll(t)
	namespaces := map[string]bool{}
	for k := range en {
		namespaces[strings.SplitN(k, ".", 2)[0]] = true
	}
	used := map[string]bool{}
	for p, s := range files {
		if p != "index.html" && !strings.HasPrefix(p, "js/") {
			continue
		}
		s = stripComments(s)
		for _, m := range reDataI18n.FindAllStringSubmatch(s, -1) {
			used[m[1]] = true
			if _, ok := en[m[1]]; !ok {
				t.Errorf("%s: data-i18n key %q is not in en.json", p, m[1])
			}
		}
		for _, m := range reTCall.FindAllStringSubmatch(s, -1) {
			used[m[1]] = true
			if _, ok := en[m[1]]; !ok {
				t.Errorf("%s: t() key %q is not in en.json", p, m[1])
			}
		}
		if p == "index.html" {
			continue // the HTML names its keys with data-i18n and $t('key'); quoted words in its attributes are not keys
		}
		for _, m := range reLiteral.FindAllStringSubmatch(s, -1) {
			if !namespaces[strings.SplitN(m[1], ".", 2)[0]] {
				continue
			}
			used[m[1]] = true
			if _, ok := en[m[1]]; !ok {
				t.Errorf("%s: literal %q looks like a locale key but en.json lacks it", p, m[1])
			}
		}
	}
	for k := range en {
		if !used[k] {
			t.Errorf("en.json key %q is not used by index.html or any script (dead translation)", k)
		}
	}
}

// TestHTMLDefaultsAreEnglish: the text inside a data-i18n node is the English fallback shown before the
// locale loads; it must equal en.json so that the first paint and the translated page never disagree.
func TestHTMLDefaultsAreEnglish(t *testing.T) {
	en := loadLocale(t, "en")
	re := regexp.MustCompile(`<(\w+)[^>]*\sdata-i18n="([A-Za-z0-9_.]+)"[^>]*>([^<]+)</`)
	html := readAll(t)["index.html"]
	n := 0
	for _, m := range re.FindAllStringSubmatch(html, -1) {
		n++
		if want := en[m[2]]; strings.TrimSpace(m[3]) != want {
			t.Errorf("index.html: <%s data-i18n=%q> says %q, en.json says %q", m[1], m[2], strings.TrimSpace(m[3]), want)
		}
	}
	if n < 20 {
		t.Fatalf("only %d bindings checked; the regexp is out of date", n)
	}
}

// TestNoExternalResources: the UI must work offline and never contact a third party (fonts, CDNs, analytics).
func TestNoExternalResources(t *testing.T) {
	ext := regexp.MustCompile(`(?i)(?:https?:)?//[a-z0-9.-]+\.[a-z]{2,}`)
	for p, s := range readAll(t) {
		if strings.HasSuffix(p, ".json") || strings.HasSuffix(p, ".woff2") || strings.HasPrefix(p, "fonts/") || strings.HasPrefix(p, "third_party/") {
			continue // data and licence texts (which name the font projects), never loaded as code
		}
		// strip /* ... */ and // comments: documentation may name sites, code may not load them
		s = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(s, "")
		s = regexp.MustCompile(`(?m)(^|\s)//[^\n]*`).ReplaceAllString(s, "")
		s = regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(s, "")
		// the SVG namespace only names the format: nothing is requested from it
		s = strings.ReplaceAll(s, `xmlns="http://www.w3.org/2000/svg"`, "")
		if m := ext.FindString(s); m != "" {
			t.Errorf("%s references an external address %q", p, m)
		}
	}
}

// TestStorageAccessIsGuarded: localStorage/sessionStorage throw in private windows and when blocked; every use
// must sit inside try { } catch on the same line (the helpers in i18n.js and app.js).
func TestStorageAccessIsGuarded(t *testing.T) {
	for p, s := range readAll(t) {
		if !strings.HasPrefix(p, "js/") {
			continue
		}
		for i, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "localStorage") || strings.Contains(line, "sessionStorage") {
				if !strings.Contains(line, "try {") && !strings.Contains(line, "storage may be blocked") {
					t.Errorf("%s:%d uses web storage outside try/catch: %s", p, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}

// TestJSParses runs `node --check` on every script (as the dashboards' TestDashboardJSParses does): a syntax
// error blanks the whole page and nothing else in `go test` would notice. It skips when node is absent.
func TestJSParses(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; the JavaScript syntax check needs it")
	}
	dir := testtmp.Dir(t)
	n := 0
	for p, s := range readAll(t) {
		if path.Ext(p) != ".js" {
			continue
		}
		// copy out of the embed: node reads files, not an embed.FS
		f := filepath.Join(dir, strings.ReplaceAll(p, "/", "_"))
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		n++
		if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("%s does not parse:\n%s", p, strings.TrimSpace(string(out)))
		}
	}
	if n < 3 {
		t.Fatalf("only %d scripts found; the check would be vacuous", n)
	}
}

// i18nScript exercises js/i18n.js against the real locale files in a stub browser: language choice
// (?lang=, browser languages, fallback to English) and {placeholder} replacement.
const i18nScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
function run(search, langs) {
  const store = {};
  const win = {
    location: { pathname: "/airband/", origin: "http://x", search },
    navigator: { languages: langs },
    localStorage: { getItem: k => (k in store ? store[k] : null), setItem: (k, v) => { store[k] = String(v); } },
    document: { documentElement: { setAttribute(k, v) { win.lang = v; } }, title: "", querySelectorAll: () => [] },
    URLSearchParams,
    fetch: async (u) => {
      const f = path.join(root, "locales", u.split("/locales/")[1]);
      if (!fs.existsSync(f)) return { ok: false, status: 404 };
      return { ok: true, status: 200, json: async () => JSON.parse(fs.readFileSync(f, "utf8")) };
    },
  };
  win.window = win;
  vm.runInNewContext(fs.readFileSync(path.join(root, "js", "i18n.js"), "utf8"), win);
  return win.AB.i18n.init().then(() => ({ AB: win.AB, win, store }));
}
(async () => {
  const out = {};
  let r = await run("", ["pt-BR", "en"]);
  out.pt = r.AB.t("status.receiving", { n: 3 });
  out.dir = r.AB.dir;
  out.lang = r.win.lang;
  out.title = r.win.document.title;
  r = await run("", ["fr-FR", "es-ES"]);
  out.es = r.AB.t("tabs.listen");
  r = await run("", ["fr-FR"]);
  out.fallback = r.AB.t("tabs.listen");
  r = await run("?lang=es", ["pt-BR"]);
  out.query = r.AB.t("tabs.listen");
  out.remembered = r.store["ab-lang"];
  out.unknown = r.AB.t("no.such.key");
  out.missingParam = r.AB.t("status.receiving");
  console.log(JSON.stringify(out));
})().catch(e => { console.error(e); process.exit(1); });
`

func TestI18nRuntime(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; the i18n runtime check needs it")
	}
	// node needs real files: materialise the embedded UI.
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
	script := filepath.Join(testtmp.Dir(t), "i18n_check.js")
	if err := os.WriteFile(script, []byte(i18nScript), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, script, root).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("bad output %q: %v", out, err)
	}
	pt, es, en := loadLocale(t, "pt"), loadLocale(t, "es"), loadLocale(t, "en")
	want := map[string]string{
		"pt":         strings.Replace(pt["status.receiving"], "{n}", "3", 1),
		"dir":        "http://x/airband/",
		"lang":       "pt",
		"title":      pt["app.title"],
		"es":         es["tabs.listen"],
		"fallback":   en["tabs.listen"],
		"query":      es["tabs.listen"],
		"remembered": "es",
		"unknown":    "no.such.key",
		// the last run is ?lang=es: a placeholder stays as written when no value is given
		"missingParam": es["status.receiving"],
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
}

// spectrumScript runs the pure parts of js/spectrum.js, js/plotview.js and js/waterfall.js in a stub browser: the binary spectrum
// frame decoder (and what it refuses), the 1/2/5 x 10^n axes, the trace smoother, peak hold, the shared zoom window,
// the point density shared by trace and waterfall, the waterfall palettes (the "receiver" one against the design's own
// LUT code), its level mapping, the history ring and the row-to-pixels mapping.
const spectrumScript = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const win = { AB: { lsGet: () => null, lsSet: () => {}, t: k => k, i18n: { lang: () => "pt" } },
  document: { readyState: "complete", getElementById: () => null, addEventListener() {} } };
win.window = win;
vm.createContext(win);
for (const f of ["plotview.js", "spectrum.js", "waterfall.js", "plothost.js"]) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win);
const AB = win.AB, S = AB.spectrum;

function frame(bins, over) {
  const b = new ArrayBuffer(40 + bins.length), v = new DataView(b);
  v.setUint8(0, 1); v.setUint8(1, 1); v.setUint16(2, 3, true); v.setUint32(4, 77, true);
  v.setFloat64(8, 118850000, true); v.setFloat64(16, 2048000, true); v.setUint32(24, bins.length, true);
  v.setFloat32(28, -120, true); v.setFloat32(32, 0.5, true); v.setFloat32(36, -97.5, true);
  new Uint8Array(b, 40).set(bins);
  if (over) over(v);
  return b;
}
const out = {};
const f = S.decodeFrame(frame([0, 100, 240, 255]));
out.decoded = f && [f.devIdx, f.seq, f.centreHz, f.spanHz, f.floorDb, f.stepDb, f.noiseDb, Array.from(f.bins).join()];
out.badVersion = S.decodeFrame(frame([1, 2], v => v.setUint8(0, 2)));
out.badKind = S.decodeFrame(frame([1, 2], v => v.setUint8(1, 2)));
out.badBins = S.decodeFrame(frame([1, 2], v => v.setUint32(24, 3, true)));
out.zeroBins = S.decodeFrame(frame([], null));
out.badSpan = S.decodeFrame(frame([1, 2], v => v.setFloat64(16, 0, true)));
out.badStep = S.decodeFrame(frame([1, 2], v => v.setFloat32(32, 0, true)));
out.short = S.decodeFrame(new ArrayBuffer(10));
out.notBuffer = S.decodeFrame(null);

out.step = S.niceStep(2048000, 10);
out.ticks = S.ticks(117826000, 119874000, 10).map(x => x / 1e6).join();
out.dec = [S.decimalsOf(200000), S.decimalsOf(100000), S.decimalsOf(25000), S.decimalsOf(1000000)];
out.levelTicks = S.ticks(-105, -15, 4).join();
out.label = [S.fmtMHz(118050000), S.fmtMHz(118000000, 1), S.fmtNum(-100, 0)];
out.scale = [S.clampScale({ referenceDb: 99, rangeDb: 1 }), S.clampScale({ referenceDb: NaN, rangeDb: 90 })];

const sm = new S.TraceSmoother(), fr = S.decodeFrame(frame([0, 0, 0, 0]));
sm.setFrame(fr);
out.smootherStart = Array.from(sm.levels).join();
const up = S.decodeFrame(frame([100, 100, 100, 100]));
sm.setFrame(up);
sm.step(80, S.PRESETS.medium);
out.rise = sm.levels[0] > -120 && sm.levels[0] < -70; // moving toward -70, not there yet
for (let i = 0; i < 40; i++) sm.step(500, S.PRESETS.medium);
out.settled = sm.levels[0] === -70 && sm.settled;
sm.setFrame(S.decodeFrame(frame([0, 0, 0, 0])));
sm.step(500, S.PRESETS.medium);
const fall = sm.levels[0];
out.decaySlowerThanAttack = fall > -120 && fall < -70;
const other = S.decodeFrame(frame([50, 50, 50, 50, 50, 50], v => v.setFloat64(8, 119000000, true)));
sm.setFrame(other);
out.reshape = [sm.levels.length, sm.levels[5], sm.settled];

const pk = new S.PeakHold();
pk.update(S.decodeFrame(frame([10, 200, 30, 40])));
pk.update(S.decodeFrame(frame([50, 20, 30, 10])));
out.peak = Array.from(pk.levels).join();

const full = { startHz: 1000, endHz: 3000 }, v = new AB.PlotView();
out.zoom1 = AB.viewWindow(full, v);
v.setZoom(2, 0.5);
out.zoom2 = AB.viewWindow(full, v);
v.setZoom(4, 0);
out.zoom4lo = AB.viewWindow(full, v);
v.setZoom(4, 7);
out.zoom4hi = AB.viewWindow(full, v);
v.setZoom(1, 0.2);
out.back = [v.factor, v.position];
// the point density: the design draws one point per 2.7 css px (512 over 1376)
out.pool = [S.poolFactor(1536, 1536), S.poolFactor(3072, 1536), S.poolFactor(100, 1376), S.poolFactor(3072, 1376)]; // one point per DEVICE pixel

// the waterfall palettes: "receiver" must be, entry by entry, what the design's script builds
const PAL = [[7,11,22],[12,28,74],[20,70,150],[30,150,190],[90,210,200],[240,230,120],[255,255,255]];
const LUT = []; for (let i = 0; i < 256; i++) { const x = i / 255 * (PAL.length - 1), k = Math.min(PAL.length - 2, Math.floor(x)), fr = x - k; LUT.push([0, 1, 2].map(j => Math.round(PAL[k][j] + (PAL[k + 1][j] - PAL[k][j]) * fr))); }
const W = AB.waterfall, rec = W.colorTable("receiver");
const unpack = v => [v & 255, (v >>> 8) & 255, (v >>> 16) & 255, v >>> 24];
out.palReceiver = Array.from(rec).every((v, i) => { const u = unpack(v); return u[0] === LUT[i][0] && u[1] === LUT[i][1] && u[2] === LUT[i][2] && u[3] === 255; });
out.palEnds = [unpack(rec[0]), unpack(rec[255])];
out.palNames = W.PALETTES.join();
out.palSizes = W.PALETTES.map(n => W.colorTable(n).length).join();
out.palGray = [unpack(W.colorTable("grayscale")[0]).slice(0, 3), unpack(W.colorTable("grayscale")[255]).slice(0, 3)];
out.palUnknown = W.colorTable("nope")[10] === rec[10];
const R = { minDb: -95, maxDb: -45 };
out.index = [W.colorIndex(-95, R), W.colorIndex(-45, R), W.colorIndex(-70, R), W.colorIndex(-200, R), W.colorIndex(0, R),
  // the reference formula
  [-95, -93.4, -70, -52.1, -45].every(db => W.colorIndex(db, R) === Math.max(0, Math.min(255, Math.round((db + 95) / 50 * 255))))];

// the history: a ring, newest first
const H = new W.History(3), mk = n => ({ centreHz: 1, spanHz: 2, floorDb: -120, stepDb: 0.5, bins: new Uint8Array([n]) });
for (let i = 1; i <= 5; i++) H.push(mk(i));
out.ring = [H.len, H.pushed, H.at(0).bins[0], H.at(1).bins[0], H.at(2).bins[0], H.at(3) === undefined, H.at(-1) === undefined];
const g0 = H.generation; H.clear();
out.ringClear = [H.len, H.at(0) === undefined, H.generation === g0 + 1];

// a row -> one colour per pixel column: bins 0..7 across a 800 kHz span, a window 1.5x wider
const row = { centreHz: 118000000, spanHz: 800000, floorDb: -120, stepDb: 0.5, bins: new Uint8Array([0, 0, 0, 100, 0, 0, 0, 0]) };
const tbl = W.colorTable("receiver"), px = new Uint32Array(30), bgPx = tbl[0];
W.rowColors(row, { startHz: 118000000 - 600000, endHz: 118000000 + 600000 }, 30, tbl, R, px); // 30 device px over 12 bins: a pixel inside a bin repeats it
const peakCol = tbl[W.colorIndex(-70, R)], noiseCol = tbl[W.colorIndex(-120, R)];
out.rowNoPool = [px[0] === 0xff160b07, px[29] === 0xff160b07, Array.from(px).filter(v => v === peakCol).length, px[13] === peakCol && px[14] === peakCol];
// 64 bins into 8 device pixels (8 bins per pixel): the maximum keeps a one-bin carrier at full height, and it is drawn in one pixel only
const wide = { centreHz: 118000000, spanHz: 640000, floorDb: -120, stepDb: 0.5, bins: new Uint8Array(64) };
wide.bins[20] = 100;
const px2 = new Uint32Array(8), per = W.rowColors(wide, { startHz: 118000000 - 320000, endHz: 118000000 + 320000 }, 8, tbl, R, px2);
out.rowPooled = [px2[2] === peakCol, px2[1] === noiseCol, px2[3] === noiseCol, Array.from(px2).filter(v => v === peakCol).length, per];
console.log(JSON.stringify(out));
`

func TestSpectrumRuntime(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; the spectrum runtime check needs it")
	}
	root := testtmp.Dir(t)
	for p, s := range readAll(t) {
		if path.Ext(p) != ".js" {
			continue
		}
		f := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(testtmp.Dir(t), "spectrum_check.js")
	if err := os.WriteFile(script, []byte(spectrumScript), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command(node, script, root).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, raw)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("bad output %q: %v", raw, err)
	}
	enc := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	want := map[string]string{
		"decoded":    `[3,77,118850000,2048000,-120,0.5,-97.5,"0,100,240,255"]`,
		"badVersion": `null`, "badKind": `null`, "badBins": `null`, "zeroBins": `null`, "badSpan": `null`,
		"badStep": `null`, "short": `null`, "notBuffer": `null`,
		"step":          `200000`,
		"ticks":         `"118,118.2,118.4,118.6,118.8,119,119.2,119.4,119.6,119.8"`,
		"dec":           `[1,1,3,0]`,
		"levelTicks":    `"-100,-80,-60,-40,-20"`,
		"label":         `["118,050","118,0","-100"]`,
		"scale":         `[{"rangeDb":20,"referenceDb":20},{"rangeDb":90,"referenceDb":-15}]`,
		"smootherStart": `"-120,-120,-120,-120"`,
		"rise":          `true`, "settled": `true`, "decaySlowerThanAttack": `true`,
		"reshape":     `[6,-95,true]`,
		"peak":        `"-95,-20,-105,-100"`,
		"zoom1":       `{"endHz":3000,"startHz":1000}`,
		"zoom2":       `{"endHz":2500,"startHz":1500}`,
		"zoom4lo":     `{"endHz":1500,"startHz":1000}`,
		"zoom4hi":     `{"endHz":3000,"startHz":2500}`,
		"back":        `[1,0.5]`,
		"pool":        `[1,2,1,2]`,
		"palReceiver": `true`, "palEnds": `[[7,11,22,255],[255,255,255,255]]`,
		"palNames": `"receiver,classic,viridis,heat,grayscale"`, "palSizes": `"256,256,256,256,256"`,
		"palGray": `[[0,0,0],[255,255,255]]`, "palUnknown": `true`,
		"index": `[0,255,128,0,255,true]`,
		"ring":  `[3,5,5,4,3,true,true]`, "ringClear": `[0,true,true]`,
		"rowNoPool": `[true,true,3,true]`, "rowPooled": `[true,true,true,1,8]`,
	}
	for k, w := range want {
		if g := enc(got[k]); g != w {
			t.Errorf("%s = %s, want %s", k, g, w)
		}
	}
}

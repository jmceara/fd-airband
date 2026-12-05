package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// phone and tablet. The pure parts (what the play button starts, why the sound cannot play, the poll that never
// freezes, the host theme) run in node with the browser stubbed; the markup is checked as text.

const b9Stub = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const out = {};
const tick = () => new Promise(r => setImmediate(r));
function mkWin(extra) {
  const timers = [], attrs = {};
  const win = Object.assign({
    AB: { lsGet: () => null, lsSet() {}, t: (k, p) => p ? k + JSON.stringify(p) : k, dir: "http://x/", i18n: { init: () => Promise.resolve(), lang: () => "en", apply() {} },
      api: { wsUrl: p => "ws://x/" + p, get: () => new Promise(() => {}), post: () => Promise.resolve({}) } },
    document: { readyState: "complete", hidden: false, addEventListener() {}, dispatchEvent() {}, getElementById: () => null,
      documentElement: { setAttribute(k, v) { attrs[k] = v; }, getAttribute: k => (k in attrs ? attrs[k] : null) } },
    location: { search: "", origin: "http://x", pathname: "/" },
    sessionStorage: { getItem: () => null, setItem() {} }, matchMedia: () => ({ matches: false }),
    setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; }, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
    CustomEvent: function () {}, TextEncoder,
    WebSocket: class { constructor() { this.readyState = 0; } send() {} close() {} }
  }, extra || {});
  win.window = win; win.globalThis = win; win.timers = timers; win.attrs = attrs;
  vm.createContext(win);
  return win;
}
const run = (win, ...files) => { for (const f of files) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win); };
`

// The big play button of the phone Scanner must never do nothing: it resumes what the pause button stopped, else it starts the
// channel being heard talking, else the first enabled one.
const startIdsScript = b9Stub + `
const win = mkWin();
run(win, "scanner.js");
const S = win.AB.scanner;
const cards = [{ id: "a", open: false, enabled: false }, { id: "b", open: false, enabled: true }, { id: "c", open: true, enabled: true }];
out.talking = S.startIds(cards, []);
out.resume = S.startIds(cards, ["b", "gone"]);
out.resumeGone = S.startIds(cards.slice(0, 2), ["gone"]);
out.firstEnabled = S.startIds([cards[0], cards[1]], []);
out.allOff = S.startIds([cards[0]], []);
out.none = S.startIds([], []);
console.log(JSON.stringify(out));
`

func TestScannerPlayStartsSomething_Regression2026(t *testing.T) {
	got := runNode(t, startIdsScript)
	expect(t, got, map[string]any{
		"talking":      []any{"c"},
		"resume":       []any{"b"},
		"resumeGone":   []any{"b"},
		"firstEnabled": []any{"b"},
		"allOff":       []any{"a"},
		"none":         []any{},
	})
}

// Why there is no sound is said on the screen: no Web Audio at all, a context the browser keeps muted, a worklet that does not
// load (the page served over plain http has none). Each of them still ends in the main-thread core where it can.
const mixerProblemScript = b9Stub + `
function ctxClass(opt) {
  const made = { sp: 0, worklet: 0, resumed: 0, inst: null };
  class Ctx {
    constructor() {
      this.state = opt.state || "running"; this.sampleRate = 48000; this.destination = {}; made.inst = this;
      if (opt.worklet) this.audioWorklet = { addModule: () => { made.worklet++; return opt.worklet === "fail" ? Promise.reject(new Error("blocked")) : Promise.resolve(); } };
    }
    createBuffer() { return {}; }
    createBufferSource() { return { connect() {}, start() {} }; }
    createScriptProcessor() { made.sp++; return { connect() {} }; }
    resume() { made.resumed++; if (opt.unmute) this.state = "running"; return Promise.resolve(); }
    close() { this.state = "closed"; }
  }
  return [Ctx, made];
}
function boot(extra) {
  const win = mkWin(extra);
  run(win, "audio-worklet.js", "mixer.js");
  return win;
}
(async () => {
  // 1. no Web Audio: the problem is "unsupported", and it clears when the listening stops
  let win = boot();
  win.AB.mixer.setListening("a", true);
  await tick();
  out.noAudio = [win.AB.mixer.problem(), win.AB.mixer.problemText()];
  win.AB.mixer.setListening("a", false);
  out.noAudioCleared = win.AB.mixer.problem();

  // 2. no AudioWorklet (plain http): the main-thread core is used, and a context that stays suspended is reported as blocked
  let [Ctx, made] = ctxClass({ state: "suspended" });
  win = boot({ AudioContext: Ctx, AudioWorkletNode: undefined });
  win.AB.mixer.setListening("a", true);
  await tick();
  out.viaScript = [made.sp, made.worklet, win.AB.mixer.problem()];
  out.resumedInTheTap = made.resumed > 0;
  win.timers.filter(x => x.ms === 1200).forEach(x => x.fn());
  out.blocked = win.AB.mixer.problem();
  made.inst.state = "running"; made.inst.onstatechange();
  out.unblocked = win.AB.mixer.problem();

  // 3. the context starts muted but the tap un-mutes it: no problem is shown
  [Ctx, made] = ctxClass({ state: "suspended", unmute: true });
  win = boot({ AudioContext: Ctx });
  win.AB.mixer.setListening("a", true);
  await tick();
  win.timers.filter(x => x.ms === 1200).forEach(x => x.fn());
  out.unmuted = win.AB.mixer.problem();

  // 4. the worklet fails to load: the same core plays on the main thread instead
  [Ctx, made] = ctxClass({ worklet: "fail" });
  win = boot({ AudioContext: Ctx, AudioWorkletNode: function () {} });
  win.AB.mixer.setListening("a", true);
  await tick(); await tick();
  out.workletFallback = [made.worklet, made.sp, win.AB.mixer.problem()];

  // 5. an audio context that cannot be created: "failed", and the next tap tries again
  let n = 0;
  win = boot({ AudioContext: function () { n++; throw new Error("no"); } });
  win.AB.mixer.setListening("a", true);
  await tick();
  out.failed = [win.AB.mixer.problem(), n];
  win.AB.mixer.setListening("a", false);
  win.AB.mixer.setListening("a", true);
  await tick();
  out.retried = n;
  // 6. background playback: with MediaStream support the mixer plays through a hidden <audio> element and sets a Media
  //    Session (the same on an http page: nothing asks for a secure context); a refused play() goes back to the plain output
  for (const refuse of [false, true]) {
    const log = { connected: null, played: 0, handlers: [], meta: null, state: "" };
    const destNode = { stream: { id: "s" } };
    class Ctx2 extends ctxClass({})[0] {
      createMediaStreamDestination() { return destNode; }
    }
    class Aud { constructor() { log.el = this; } setAttribute() {} play() { log.played++; return refuse ? Promise.reject(new Error("no")) : Promise.resolve(); } pause() { log.paused = true; } }
    class Meta { constructor(m) { Object.assign(this, m); } }
    const ms = { setActionHandler: (n) => log.handlers.push(n), set metadata(v) { log.meta = v; }, set playbackState(v) { log.state = v; } };
    const win2 = boot({ AudioContext: class extends Ctx2 { createScriptProcessor() { return { connect(d) { log.connected = d; }, disconnect() { log.disc = true; } }; } },
      AudioWorkletNode: undefined, Audio: Aud, MediaMetadata: Meta, navigator: { mediaSession: ms } });
    win2.AB.mixer.setListening("a", true);
    await tick(); await tick();
    out["media" + refuse] = [log.connected === destNode, log.played, log.handlers.join(","), log.meta && log.meta.title, !!log.disc, !!log.paused];
  }
  // 7. no MediaStream support: the node plays straight to the context's output as before
  { let to = null;
    class Ctx3 extends ctxClass({})[0] { createScriptProcessor() { return { connect(d) { to = d; } }; } }
    const win3 = boot({ AudioContext: Ctx3, AudioWorkletNode: undefined });
    win3.AB.mixer.setListening("a", true);
    await tick();
    out.direct = to !== null && typeof to === "object" && !to.stream; }
  console.log(JSON.stringify(out));
})();
`

func TestMixerSaysWhyThereIsNoSound(t *testing.T) {
	got := runNode(t, mixerProblemScript)
	expect(t, got, map[string]any{
		"noAudio":         []any{"unsupported", "audio.unsupported"},
		"noAudioCleared":  "",
		"viaScript":       []any{1, 0, ""},
		"resumedInTheTap": true,
		"blocked":         "blocked",
		"unblocked":       "",
		"unmuted":         "",
		"workletFallback": []any{1, 1, ""},
		"failed":          []any{"failed", 2},
		"retried":         4,
		"mediafalse":      []any{true, 1, "play,pause", "Airband", false, false},
		"mediatrue":       []any{false, 1, "play,pause", "Airband", true, true},
		"direct":          true,
	})
}

// The status poll is the heartbeat of the page (levels, plan, dongles). A view that throws, or a poll that never answers, must
// not stop it; and inside a host application the panel follows the dashboard theme, live.
const appScript = b9Stub + `
(async () => {
  const bodyVars = { "--bg": "#ffffff" };
  const observers = [];
  const parentWin = {
    document: { body: {}, documentElement: {} },
    getComputedStyle: () => ({ getPropertyValue: n => bodyVars[n] || "", backgroundColor: "rgb(0, 0, 0)" })
  };
  let statusCalls = 0;
  const win = mkWin({ location: { search: "?embed=1", origin: "http://x", pathname: "/" }, parent: parentWin,
    MutationObserver: class { constructor(cb) { observers.push(cb); } observe() {} } });
  win.AB.api.get = (p) => { if (p === "auth") return Promise.resolve({ enabled: false }); statusCalls++; return Promise.resolve({ engine: { devices: [], channels: [] } }); };
  run(win, "app.js");
  win.AB.app.onStatus(() => { throw new Error("a view broke"); });
  await tick(); await tick(); await tick();
  out.theme1 = win.attrs["data-theme"];
  bodyVars["--bg"] = "#0d1117";
  observers.forEach(cb => cb());
  out.theme2 = win.attrs["data-theme"];
  bodyVars["--bg"] = "rgb(240, 246, 255)";
  observers.forEach(cb => cb());
  out.theme3 = win.attrs["data-theme"];
  out.statusCalls = statusCalls;
  out.nextPollScheduled = win.timers.some(x => x.ms === 2000);
  console.log(JSON.stringify(out));
})();
`

func TestAppPollSurvivesAThrowingViewAndFollowsTheHostTheme(t *testing.T) {
	got := runNode(t, appScript)
	expect(t, got, map[string]any{
		"theme1":            "light",
		"theme2":            "dark",
		"theme3":            "light",
		"statusCalls":       1,
		"nextPollScheduled": true,
	})
}

func TestB9Markup(t *testing.T) {
	files := readAll(t)
	html, css := files["index.html"], files["css/airband.css"]
	// the three controls of a channel card say what they do (tooltip, accessible name) and, on a phone or tablet, in words
	for _, want := range []string{`:title="$t('card.listen_title')"`, `:title="$t('card.solo_title')"`, `:aria-label="$t('card.solo_aria', {name: c.name})"`,
		`:title="$t('card.volume_title')"`, `x-text="$t('card.listen_cap')"`, `x-text="$t('card.volume_cap')"`, `data-i18n="card.help"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	// the editor: scrolled to and named, the toggles with their hints, one per row on a phone
	for _, want := range []string{`x-ref="form"`, `:class="{editing: editing}"`, `class="opts"`, `data-i18n="edit.nb_hint"`, `data-i18n="edit.limiter_hint"`, `data-i18n="edit.eq_hint"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	// every option of Settings carries a hint
	i, j := strings.Index(html, `data-panel="settings"`), strings.Index(html, "</main>")
	settings := html[i:j]
	if n, h := strings.Count(settings, `class="toggle"`)+len(regexp.MustCompile(`<select `).FindAllString(settings, -1)), strings.Count(settings, `class="hint"`); h < n-1 {
		t.Errorf("Settings has %d switches and lists but only %d hints", n, h)
	}
	// the phone: the compact spectrum above the Scanner with a switch to hide it, and the 360 px layout cannot overflow
	for _, want := range []string{`'no-spec': !$store.app.phSpec`, `$store.app.togglePhSpec()`, `x-show="problem"`, `x-show="waiting"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, want := range []string{"#p-listen > .spec-wrap{order:-1", "#p-listen.no-spec > .spec-wrap{display:none}", ".two{grid-template-columns:minmax(0,1fr)}",
		"minmax(min(290px,100%),1fr)", ".phone .ctrl button{width:44px;height:44px", ".opt .hint{", ".ch-help{display:block", "body{margin:0}"} {
		if !strings.Contains(css, want) {
			t.Errorf("airband.css lacks %s", want)
		}
	}
	// the form is brought into view and its first field focused
	js := files["js/channels.js"]
	for _, want := range []string{"reveal: function", "scrollIntoView", `getElementById("freqIn")`, "this.reveal()"} {
		if !strings.Contains(js, want) {
			t.Errorf("channels.js lacks %s", want)
		}
	}
	// a poll that cannot end: the next one is scheduled whatever the answer was
	app := files["js/app.js"]
	for _, want := range []string{".then(done, done)", "function watchdog", "followHost"} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
	// the spectrum and the waterfall are dark in both themes (the page's own tokens are not used for them)
	if strings.Count(css, "--spec-bg:#070b16") != 1 {
		t.Error("--spec-bg must be defined once, in :root only: the spectrum stays dark in the light theme")
	}
}

// The spectrum socket opened while the host frame was still narrow kept that width (256 bins) on a wide PC screen:
// a resize during the connection was dropped because negotiate needs an open socket. The width is asked again on open.
func TestSpectrumSocketRenegotiatesWidthOnOpen_Regression(t *testing.T) {
	src, err := os.ReadFile("js/spectrum.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if !strings.Contains(s, "ws.onopen = function () { negotiate(); };") {
		t.Error("openSocket must call negotiate() when the socket opens")
	}
	if !strings.Contains(s, "w.onopen = w.onclose") {
		t.Error("closeSocket must drop the onopen handler too")
	}
}

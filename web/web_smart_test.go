package web

import (
	"strings"
	"testing"
)

// Active-frequency discovery, voice-activity detection and RF health in the UI: the Settings switches write only what
// differs from the documented defaults, the channel editor maps its voice-detection choice, the discovery card's rows,
// and a dongle's noise-floor line.

const smartScript = b5Stub + `
load("freq.js", "config.js", "channels.js", "devices.js");
const C = AB.config;
out.state = C.watchState({ watch: { discovery: false, vad: true, rf_health: false, rf_health_rise_db: 10, rf_health_minutes: 30 } });
let cfg = { watch: {} };
C.applyWatch(cfg, { emergency: true, aircraft: true, radius: 50, snippet: false, discovery: true, vad: false, rf: true, rise: 6, minutes: 10 });
out.applyDefault = JSON.parse(JSON.stringify(cfg.watch));
C.applyWatch(cfg, { emergency: true, aircraft: true, radius: 50, snippet: false, discovery: false, vad: true, rf: false, rise: 3, minutes: 60 });
out.applyAll = cfg.watch;
// the least audio of a voice: typed in seconds, kept in ms; the default (0.24 s) and a bad value write nothing, 0 is kept
out.vadMin = [0.24, 3, 0, 0.5, "", "abc", 61, -1].map(function (s) {
  const c = { watch: {} };
  C.applyWatch(c, { vad: true, vadMin: s });
  return c.watch.vad_min_voice_ms === undefined ? "absent" : c.watch.vad_min_voice_ms;
});
// the short-opening length: seconds typed, ms kept; the default (1.5 s) and a bad value write nothing, 0 (rule off) is kept
out.vadShort = [1.5, 2.5, 0, "", "abc", 61, -1].map(function (s) {
  const c = { watch: {} };
  C.applyWatch(c, { vad: true, vadShort: s });
  return c.watch.vad_short_open_ms === undefined ? "absent" : c.watch.vad_short_open_ms;
});
out.vadShortState = [{}, { watch: { vad_short_open_ms: 0 } }, { watch: { vad_short_open_ms: 2500 } }].map(function (c) { return C.watchState(c).vadShort; });
out.vadMinState = [{}, { watch: { vad_min_voice_ms: 0 } }, { watch: { vad_min_voice_ms: 4000 } }].map(function (c) { return C.watchState(c).vadMin; });

const H = AB.channels;
const base = { freq: "118,1", name: "", prio: false, mode: "am", sq: "auto", sqLevel: "", bw: "auto", bwCustom: 0, notch: "auto", nr: "light",
  nb: false, limiter: true, eq: false, watch: null, lat: "", lon: "", radius: "" };
out.vad = ["default", "on", "off"].map(v => { const c = H.buildChannel(Object.assign({}, base, { vad: v }), null, []); return c.vad === undefined ? "absent" : c.vad; });
out.draft = [undefined, true, false].map(v => H.draftOf({ id: "x", freq_hz: 118100000, mode: "am", squelch: { mode: "auto" }, vad: v }).vad);
out.rows = H.discoveryRows([{ freq_hz: 118875000, hits_today: 12 }, { freq_hz: 118858333, hits_today: 3 }]).map(r => [r.hz, r.mhz, r.text]);
out.rowsNone = H.discoveryRows(undefined);

const dev = { configured: [{ id: "rtl-1", driver: "rtlsdr", serial: "1", enabled: true, sample_rate: 0, gain: "auto", ppm: 0 }],
  metrics: [{ id: "rtl-1", state: "running", mode: "fixed", centre_hz: 118850000, rf: { ready: true, alarm: true, floor_db: -61.6, rise_db: 8.4 } }],
  detected: [] };
out.rf = AB.devices.build(dev, { windows: [], devices: [] }, { scan: {} })[0].kv.filter(r => r.k === "dev.kv_rf").map(r => r.v);
dev.metrics[0].rf = { ready: false, floor_db: -70 };
out.rfNotReady = AB.devices.build(dev, { windows: [], devices: [] }, { scan: {} })[0].kv.filter(r => r.k === "dev.kv_rf").length;
console.log(JSON.stringify(out));
`

func TestSmartFeaturesRuntime(t *testing.T) {
	got := runNode(t, smartScript)
	expect(t, got, map[string]any{
		"state":         map[string]any{"emergency": true, "aircraft": true, "radius": 50, "snippet": false, "discovery": false, "vad": true, "rf": false, "rise": 10, "minutes": 30, "vadMin": 0.24, "vadShort": 1.5},
		"applyDefault":  map[string]any{},
		"applyAll":      map[string]any{"discovery": false, "vad": true, "rf_health": false, "rf_health_rise_db": 3, "rf_health_minutes": 60},
		"vadMin":        []any{"absent", 3000, 0, 500, "absent", "absent", "absent", "absent"},
		"vadMinState":   []any{0.24, 0, 4},
		"vadShort":      []any{"absent", 2500, 0, "absent", "absent", "absent", "absent"},
		"vadShortState": []any{1.5, 0, 2.5},
		"vad":           []any{"absent", true, false},
		"draft":         []any{"default", "on", "off"},
		"rows":          []any{[]any{118875000, "118,875", `disc.heard{"n":12}`}, []any{118858333, "118,8583", `disc.heard{"n":3}`}},
		"rowsNone":      []any{},
		"rf":            []any{`dev.rf_alarm{"floor":-62,"db":8}`},
		"rfNotReady":    0,
	})
}

func TestSmartFeaturesMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`x-data="abDiscover"`, `@click="add(r)"`, `@click="dismiss(r)"`, `x-model="f.vad"`,
		`x-model="watch.discovery"`, `x-model="watch.vad"`, `x-model.number="watch.vadMin"`, `x-show="watch.vad"`, `x-model="watch.rf"`, `x-model.number="watch.rise"`, `x-model.number="watch.minutes"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	// Every switch of the three features is an Advanced control (acceptance: on/off in Advanced, default documented).
	for _, id := range []string{`id="s14"`, `id="s15"`, `id="s16"`, `id="s17"`, `id="s18"`, `id="vadIn"`} {
		i := strings.Index(html, id)
		if i < 0 {
			t.Errorf("index.html lacks %s", id)
			continue
		}
		if div := html[strings.LastIndex(html[:i], "<div"):i]; !strings.Contains(div, `adv"`) {
			t.Errorf("%s is not an Advanced control: %s", id, div)
		}
	}
	// Each hint says the default, in every language.
	for _, lang := range []string{"en", "pt", "es"} {
		loc := loadLocale(t, lang)
		word := map[string]string{"en": "default", "pt": "padrão", "es": "defecto"}[lang]
		for _, k := range []string{"set.watch_disc_hint", "set.watch_vad_hint", "set.watch_rf_hint", "set.watch_rise_hint"} {
			if !strings.Contains(loc[k], word) {
				t.Errorf("%s %s does not state the default: %q", lang, k, loc[k])
			}
		}
	}
}

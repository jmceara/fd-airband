package web

import (
	"strings"
	"testing"
)

// The automatic watches: the Settings switches write only what differs from the default, the channel editor maps the
// emergency watch (by frequency unless said) and the channel's area, and the Activity rows show the aircraft nearby.

const watchScript = b5Stub + `
load("freq.js", "config.js", "channels.js", "activity.js");
const C = AB.config;
out.state0 = C.watchState({});
out.state1 = C.watchState({ watch: { emergency: false, aircraft: false, radius_km: 25, iq_snippet: true } });
let cfg = { watch: {} };
C.applyWatch(cfg, { emergency: true, aircraft: true, radius: 50, snippet: false });
out.applyDefault = JSON.parse(JSON.stringify(cfg.watch));
C.applyWatch(cfg, { emergency: false, aircraft: false, radius: 100, snippet: true });
out.applyAll = cfg.watch;
cfg = {};
C.applyWatch(cfg, { emergency: true, aircraft: true, radius: 50, snippet: true });
out.applyNoBlock = cfg.watch;
out.guard = [C.isGuard(121500000), C.isGuard(243000000), C.isGuard(118100000)];

const H = AB.channels;
const base = { freq: "121,5", name: "", prio: false, mode: "am", sq: "auto", sqLevel: "", bw: "auto", bwCustom: 0, notch: "auto", nr: "light",
  nb: false, limiter: true, eq: false, watch: null, lat: "", lon: "", radius: "" };
out.guardNew = H.buildChannel(base, null, []).watch === undefined;
out.guardOff = H.buildChannel(Object.assign({}, base, { watch: false }), null, []).watch;
out.twrOn = H.buildChannel(Object.assign({}, base, { freq: "118,1", watch: true }), null, []).watch;
out.twrSame = H.buildChannel(Object.assign({}, base, { freq: "118,1", watch: false }), null, []).watch === undefined;
out.area = H.buildChannel(Object.assign({}, base, { lat: "-23,4356", lon: " -46.4731 ", radius: "20" }), null, []).area;
out.areaNoRadius = H.buildChannel(Object.assign({}, base, { lat: "-23.4", lon: "-46.4" }), null, []).area;
out.areaHalf = H.buildChannel(Object.assign({}, base, { lat: "-23.4" }), null, []).area === undefined;
out.areaBad = H.buildChannel(Object.assign({}, base, { lat: "-95", lon: "10" }), null, []).area === undefined;
const d = H.draftOf({ id: "x", freq_hz: 118100000, mode: "am", squelch: { mode: "auto" }, watch: true, area: { lat: -23.4, lon: -46.4, radius_km: 20 } });
out.draft = [d.watch, d.lat, d.lon, d.radius];
out.draftGuard = H.draftOf({ id: "g", freq_hz: 121500000, mode: "am", squelch: { mode: "auto" } }).watch;

const A = AB.activity;
out.ac = A.aircraft([{ hex: "E49001", callsign: "PTABC", alt_ft: 800, dist_km: 3 }, { hex: "E48ABC", dist_km: 9.46 },
  { hex: "A", dist_km: 1 }, { hex: "B", dist_km: 2 }]);
out.acNone = A.aircraft(undefined);
const rows = A.rows([{ id: 1, start: "2026-12-02T10:00:00Z", channel: "emg", duration_ms: 1000, level_db: -40, snr_db: 20,
  aircraft: [{ hex: "E49001", callsign: "PTABC", dist_km: 3 }] }], false, null);
out.row = [rows[0].ac, rows[0].acTitle];
console.log(JSON.stringify(out));
`

func TestWatchRuntime(t *testing.T) {
	got := runNode(t, watchScript)
	expect(t, got, map[string]any{
		"state0": map[string]any{"emergency": true, "aircraft": true, "radius": 50, "snippet": false,
			"discovery": true, "vad": false, "rf": true, "rise": 6, "minutes": 10, "vadMin": 0.24, "vadShort": 1.5},
		"state1": map[string]any{"emergency": false, "aircraft": false, "radius": 25, "snippet": true,
			"discovery": true, "vad": false, "rf": true, "rise": 6, "minutes": 10, "vadMin": 0.24, "vadShort": 1.5},
		"applyDefault": map[string]any{},
		"applyAll":     map[string]any{"emergency": false, "aircraft": false, "radius_km": 100, "iq_snippet": true},
		"applyNoBlock": map[string]any{"iq_snippet": true},
		"guard":        []any{true, true, false},
		"guardNew":     true,
		"guardOff":     false,
		"twrOn":        true,
		"twrSame":      true,
		"area":         map[string]any{"lat": -23.4356, "lon": -46.4731, "radius_km": 20},
		"areaNoRadius": map[string]any{"lat": -23.4, "lon": -46.4},
		"areaHalf":     true,
		"areaBad":      true,
		"draft":        []any{true, "-23.4", "-46.4", "20"},
		"draftGuard":   true,
		"ac":           "PTABC 800 ft 3,0 km · E48ABC 9,5 km · A 1,0 km · +1",
		"acNone":       "",
		"row":          []any{"PTABC 3,0 km", "PTABC E49001"},
	})
}

func TestWatchMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`class="badge-emg" x-show="c.emg"`, `'emg-on': c.emg && c.open`, `:checked="watchChecked"`,
		`id="latIn"`, `id="lonIn"`, `id="radIn"`, `x-model="aircraft"`, `x-show="acSource"`, `data-i18n="act.aircraft_hint"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	// Each watch switch is an Advanced control.
	for _, id := range []string{`id="s10"`, `id="s11"`, `id="s12"`, `id="s13"`} {
		i := strings.Index(html, id)
		if i < 0 {
			t.Errorf("index.html lacks %s", id)
			continue
		}
		if div := html[strings.LastIndex(html[:i], "<div"):i]; !strings.Contains(div, `adv"`) {
			t.Errorf("%s is not an Advanced control: %s", id, div)
		}
	}
	// The UI says the aircraft are an indication, never a claim, in every language.
	for _, lang := range []string{"en", "pt", "es"} {
		loc := loadLocale(t, lang)
		for _, k := range []string{"act.aircraft_hint", "set.watch_ac_hint"} {
			if v := loc[k]; !strings.Contains(v, map[string]string{"en": "never", "pt": "nunca", "es": "nunca"}[lang]) {
				t.Errorf("%s %s does not say it is never a confirmation: %q", lang, k, v)
			}
		}
	}
}

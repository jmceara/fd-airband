package web

import (
	"strings"
	"testing"
)

// Activity, Devices, Settings, the first-use assistant and the phone "Scanner". The pure parts (view models, form <-> config
// mapping, the bias-tee rules) run in node with the browser stubbed; the markup is checked as text.

const b5Stub = `
const fs = require("fs"), path = require("path"), vm = require("vm");
const root = process.argv[2];
const win = { AB: { lsGet: () => null, lsSet() {}, t: (k, p) => p ? k + JSON.stringify(p) : k, i18n: { lang: () => "pt" },
    app: { onTab() {}, onStatus() {} }, events: { on() {} }, mixer: {}, api: {}, channels: { get: () => null, onChange() {} } },
  document: { readyState: "complete", addEventListener() {} } };
win.window = win;
vm.createContext(win);
const load = (...fs_) => { for (const f of fs_) vm.runInContext(fs.readFileSync(path.join(root, "js", f), "utf8"), win); };
const AB = win.AB;
const out = {};
`

// ---------------------------------------------------------------------------------------------------------------------
// The antenna feed (bias-tee) follows the driver's Capabilities: the three cases of the checklist.

const biasScript = b5Stub + `
load("config.js", "devices.js");
const V = AB.devices.biasView;
const off = { bias_tee: false }, on = { bias_tee: true };
const pick = v => [v.shown, v.checked, v.disabled, v.note];
// case 1: BiasTee = false (a remote rtl_tcp receiver, a file) or capabilities not known (device not open): no switch at all
out.hiddenNoBias = pick(V({ bias_tee: false, bias_tee_locked: false, bias_tee_read: false }, off));
out.hiddenNotOpen = pick(V(null, on));
out.hiddenEvenIfConfigured = pick(V({ bias_tee: false }, on));
// case 2: BiasTeeLocked: on and disabled, with the warning, whatever the file says (and even when BiasTee itself is false)
out.locked = pick(V({ bias_tee: true, bias_tee_locked: true }, off));
out.lockedNoSwitch = pick(V({ bias_tee: false, bias_tee_locked: true }, off));
out.lockedCls = V({ bias_tee: true, bias_tee_locked: true }, off).cls;
// case 3: a switch, off by default; the note says what the hardware confirmed (BiasTeeReader) or that it cannot say
const rd = { bias_tee: true, bias_tee_read: true };
out.switchDefaultOff = pick(V(Object.assign({ bias_tee_on: false }, rd), undefined));
out.switchOffRead = pick(V(Object.assign({ bias_tee_on: false }, rd), off));
out.switchOnConfirmed = pick(V(Object.assign({ bias_tee_on: true }, rd), on));
out.switchOnMismatch = pick(V(Object.assign({ bias_tee_on: false }, rd), on));
out.switchOffButHardwareOn = pick(V(Object.assign({ bias_tee_on: true }, rd), off));
out.switchOnReadFailed = pick(V(rd, on));
out.switchOnUnreadable = pick(V({ bias_tee: true, bias_tee_read: false }, on));
out.switchOffUnreadable = pick(V({ bias_tee: true, bias_tee_read: false }, off));
out.classes = [V(Object.assign({ bias_tee_on: true }, rd), on).cls, V(Object.assign({ bias_tee_on: false }, rd), on).cls];
// a device claimed from the detected list starts with the feed off
out.claim = AB.config.claimDevice({ id: "rtl-1", driver: "rtlsdr", serial: "0001", name: "x" });
console.log(JSON.stringify(out));
`

func TestBiasTeeSwitchFollowsCapabilities(t *testing.T) {
	got := runNode(t, biasScript)
	expect(t, got, map[string]any{
		// [shown, checked, disabled, note]
		"hiddenNoBias":           []any{false, false, false, ""},
		"hiddenNotOpen":          []any{false, false, false, ""},
		"hiddenEvenIfConfigured": []any{false, false, false, ""},
		"locked":                 []any{true, true, true, "locked"},
		"lockedNoSwitch":         []any{true, true, true, "locked"},
		"lockedCls":              "wrn",
		"switchDefaultOff":       []any{true, false, false, ""},
		"switchOffRead":          []any{true, false, false, ""},
		"switchOnConfirmed":      []any{true, true, false, "confirmed"},
		"switchOnMismatch":       []any{true, true, false, "mismatch"},
		"switchOffButHardwareOn": []any{true, false, false, "mismatch"},
		"switchOnReadFailed":     []any{true, true, false, "unconfirmed"},
		"switchOnUnreadable":     []any{true, true, false, "unverified"},
		"switchOffUnreadable":    []any{true, false, false, ""},
		"classes":                []any{"ok", "wrn"},
		"claim": map[string]any{"id": "rtl-1", "driver": "rtlsdr", "enabled": true, "sample_rate": 0, "gain": "auto", "ppm": 0, "bias_tee": false,
			"serial": "0001"},
	})
}

// The markup binds the switch to those rules: hidden unless shown, checked and disabled from the view model, the note under it.
func TestDevicesMarkupBindsTheBiasTeeSwitch(t *testing.T) {
	html := readAll(t)["index.html"]
	i := strings.Index(html, `:id="'bt-' + c.id"`)
	if i < 0 {
		t.Fatal("no bias-tee switch in index.html")
	}
	line := html[strings.LastIndex(html[:i], `<div class="opt"`):]
	line = line[:strings.Index(line, "</label>")]
	for _, want := range []string{`x-show="!c.file && c.bias.shown"`, `:checked="c.bias.disabled || c.f.bias"`, `:disabled="c.bias.disabled || c.busy"`, `dev.bias`} {
		if !strings.Contains(line, want) {
			t.Errorf("bias-tee switch lacks %s: %s", want, line)
		}
	}
	if !strings.Contains(html, `x-show="c.bias.shown && biasNote(c)"`) {
		t.Error("the bias-tee note is not bound to biasNote(c)")
	}
	// the three notes the rules can raise exist in every language
	for _, lang := range locales {
		m := loadLocale(t, lang)
		for _, k := range []string{"dev.bias", "dev.bias_locked", "dev.bias_confirmed", "dev.bias_mismatch", "dev.bias_unconfirmed", "dev.bias_unverified"} {
			if strings.TrimSpace(m[k]) == "" {
				t.Errorf("%s.json lacks %s", lang, k)
			}
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// Devices: the cards built from GET devices + GET plan + GET config

const devicesScript = b5Stub + `
load("config.js", "devices.js");
const cfg = { scan: { dwell_ms: 120, max_hold_s: 30 } };
const caps = (o) => Object.assign({ bias_tee: true, bias_tee_locked: false, bias_tee_read: true, auto_gain: true, ppm: true, gains_db: [0, 10, 49.6], sample_rates: [1024000, 2048000, 2400000] }, o);
const body = {
  configured: [
    { id: "rtl-1", driver: "rtlsdr", serial: "0001", enabled: true, sample_rate: 0, gain: "auto", ppm: 2, bias_tee: false },
    { id: "rtl-2", driver: "rtlsdr", serial: "0002", enabled: true, sample_rate: 2400000, gain: "38.6", ppm: -1, bias_tee: true },
    { id: "tcp-1", driver: "rtltcp", url: "rtl_tcp://192.0.2.20:1234", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false },
    { id: "off-1", driver: "rtlsdr", serial: "0005", enabled: false, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false }
  ],
  metrics: [
    { id: "rtl-1", state: "running", mode: "fixed", centre_hz: 118850000, dropped: 2, gaps: 1, caps: caps({ bias_tee_on: false }) },
    { id: "rtl-2", state: "running", mode: "scan", dropped: 0, gaps: 0, caps: caps({ bias_tee_locked: true }) },
    { id: "tcp-1", state: "failed", err: "dial: refused", caps: caps({ bias_tee: false, bias_tee_read: false }) }
  ],
  detected: [
    { key: "rtlsdr:0001", driver: "rtlsdr", id: "rtl-1", serial: "0001", name: "RTL-SDR Blog V4", state: "running" },
    { key: "rtlsdr:0002", driver: "rtlsdr", id: "rtl-2", serial: "0002", name: "RTL-SDR Blog V3", state: "running" },
    { key: "rtlsdr:0003", driver: "rtlsdr", id: "rtl-3", serial: "0003", name: "RTL-SDR (ADS-B)", state: "busy", owner: "dump1090", external: true },
    { key: "rtlsdr:0004", driver: "rtlsdr", id: "rtl-4", serial: "0004", name: "RTL-SDR spare", state: "detected" }
  ]
};
const plan = { windows: [{ lo_hz: 121000000, hi_hz: 122000000 }, { lo_hz: 127000000, hi_hz: 128500000 }],
  devices: [{ device: "rtl-2", mode: "scan", windows: [0, 1], cycle_ms: 400 }] };
const cards = AB.devices.build(body, plan, cfg);
out.kinds = cards.map(c => [c.key, c.kind, c.pillCls]);
out.titles = cards.map(c => c.title);
out.kv1 = cards[0].kv.map(r => r.k + "=" + r.v);
out.kv2 = cards[1].kv.map(r => r.k + "=" + r.v);
out.kvRemote = cards[2].kv.map(r => r.k + "=" + r.v);
out.pills = cards.map(c => c.pillText);
out.bias = cards.slice(0, 4).map(c => [c.bias.shown, c.bias.disabled, c.bias.note]);
out.scan = cards.slice(0, 3).map(c => c.isScan);
out.remote = cards.slice(0, 3).map(c => c.remote);
out.gainHint = cards[0].gainHint;
out.rates = cards[0].rates.map(r => r.v + ":" + r.t);
out.held = [cards[4].kind, cards[4].pillText];
out.free = [cards[5].kind, cards[5].text, cards[5].det.id];
// the form <-> configuration mapping
const f1 = AB.devices.formOf(body.configured[1]);
out.form = [f1.gain, f1.gainDb, f1.ppm, f1.rate, f1.bias];
const f0 = AB.devices.formOf(body.configured[0]);
out.formAuto = [f0.gain, f0.gainDb, f0.ppm, f0.rate, f0.bias];
const c = JSON.parse(JSON.stringify({ devices: body.configured, scan: cfg.scan }));
AB.devices.applyForm(c, { id: "rtl-1", isScan: false, bias: { disabled: false }, f: { gain: "manual", gainDb: "30.5", ppm: "-3", rate: "2400000", bias: true } });
out.applied = [c.devices[0].gain, c.devices[0].ppm, c.devices[0].sample_rate, c.devices[0].bias_tee, c.devices[1].ppm];
AB.devices.applyForm(c, { id: "rtl-1", isScan: false, bias: { disabled: false }, f: { gain: "manual", gainDb: "", ppm: "0", rate: "0", bias: false } });
out.manualWithoutValue = [c.devices[0].gain, c.devices[0].bias_tee];
// a locked dongle: the switch cannot change the file
AB.devices.applyForm(c, { id: "rtl-2", isScan: true, bias: { disabled: true }, f: { gain: "auto", gainDb: "", ppm: "1", rate: "0", bias: false, dwell: "200", hold: "45" } });
out.locked = [c.devices[1].bias_tee, c.scan.dwell_ms, c.scan.max_hold_s];
out.unknown = AB.devices.applyForm(c, { id: "nope", f: {}, bias: {} });
out.rateLabels = [AB.devices.rateLabel(2048000), AB.devices.rateLabel(2400000), AB.devices.rateLabel(250000)];
// adding a remote receiver by URL
const R = AB.config.remoteDevice;
out.remote1 = R("rtl_tcp://192.0.2.20:1234", []);
out.remote2 = R("soapy://remote=sdr.lan", ["soapy-sdr-lan"]);
out.remoteBad = [R("http://x", []), R("rtl_tcp://", []), R("", []), R("spyserver", [])];
out.remoteDrivers = ["spyserver://h:5555", "sdrpp://h:5259", "RTL_TCP://h:1"].map(u => R(u, []).driver);
console.log(JSON.stringify(out));
`

func TestDevicesRuntime(t *testing.T) {
	got := runNode(t, devicesScript)
	expect(t, got, map[string]any{
		"kinds": []any{[]any{"c-rtl-1", "cfg", "ok"}, []any{"c-rtl-2", "cfg", "warn"}, []any{"c-tcp-1", "cfg", "bad"}, []any{"c-off-1", "cfg", ""},
			[]any{"d-rtlsdr:0003", "held", ""}, []any{"d-rtlsdr:0004", "free", ""}},
		"titles": []any{`dev.title{"n":1,"name":"RTL-SDR Blog V4"}`, `dev.title{"n":2,"name":"RTL-SDR Blog V3"}`, `dev.title_remote{"name":"tcp-1"}`,
			`dev.title{"n":3,"name":"off-1"}`, `dev.title{"n":4,"name":"RTL-SDR (ADS-B)"}`, `dev.title{"n":5,"name":"RTL-SDR spare"}`},
		"kv1":                []any{"dev.kv_serial=0001", "dev.kv_centre=118,850 MHz", "dev.kv_lost=3"},
		"kv2":                []any{"dev.kv_serial=0002", "dev.kv_windows=121,50 · 127,75 MHz", "dev.kv_cycle=0,4 s", "dev.kv_lost=0"},
		"kvRemote":           []any{"dev.kv_addr=rtl_tcp://192.0.2.20:1234", "dev.kv_lost=0", "dev.kv_error=dial: refused"},
		"pills":              []any{"dev.st_live", "dev.st_scan", "dev.st_failed", "dev.st_off", `dev.held_by{"owner":"dump1090"}`, "dev.available"},
		"bias":               []any{[]any{true, false, ""}, []any{true, true, "locked"}, []any{false, false, ""}, []any{false, false, ""}},
		"scan":               []any{false, true, false},
		"remote":             []any{false, false, true},
		"gainHint":           `dev.gain_hint{"lo":"0","hi":"49,6","n":3}`,
		"rates":              []any{`1024000:1,024 MS/s`, `2048000:2,048 MS/s dev.recommended`, `2400000:2,4 MS/s`},
		"free":               []any{"free", "dev.free_text", "rtl-4"},
		"held":               []any{"held", `dev.held_by{"owner":"dump1090"}`},
		"form":               []any{"manual", "38.6", -1, "2400000", true},
		"formAuto":           []any{"auto", "", 2, "0", false},
		"applied":            []any{"30.5", -3, 2400000, true, -1},
		"manualWithoutValue": []any{"auto", false},
		"locked":             []any{true, 200, 45},
		"unknown":            false,
		"rateLabels":         []any{"2,048 MS/s", "2,4 MS/s", "0,25 MS/s"},
		"remote1": map[string]any{"id": "rtltcp-192-0-2-20-1234", "driver": "rtltcp", "url": "rtl_tcp://192.0.2.20:1234", "enabled": true, "sample_rate": 0,
			"gain": "auto", "ppm": 0, "bias_tee": false},
		"remote2":       map[string]any{"id": "soapy-sdr-lan-2", "driver": "soapy", "url": "soapy://remote=sdr.lan", "enabled": true, "sample_rate": 0, "gain": "auto", "ppm": 0, "bias_tee": false},
		"remoteBad":     []any{nil, nil, nil, nil},
		"remoteDrivers": []any{"spyserver", "sdrpp", "rtltcp"},
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// Settings: the card state <-> the document; the mixers

const settingsScript = b5Stub + `
load("config.js", "settings.js");
const mk = () => ({
  audio: { rate_hz: 8000, stream_codec: "adpcm" },
  channels: [
    { id: "twr", label: "Torre", freq_hz: 118050000, enabled: true, priority: false },
    { id: "app", label: "Controle", freq_hz: 119550000, enabled: true, priority: true },
    { id: "gnd", label: "Solo", freq_hz: 121900000, enabled: true, priority: false }
  ],
  mixers: [{ id: "m1", label: "Torre + Solo", inputs: [{ ch: "twr", gain_db: -6, pan: -0.3 }, { ch: "gnd", gain_db: 0, pan: 0.3 }] }],
  outputs: [
    { id: "rec", type: "file", enabled: true, sources: ["twr"], file: { dir: "recordings", per_transmission: true, format: "wav", max_age_days: 7, max_gb: 2 } },
    { id: "ice", type: "icecast", enabled: true, sources: ["mix:m1"], icecast: { url: "icecast://h:8000/x", user: "source", bitrate_kbps: 32 } }
  ],
  transcription: { mode: "off", model: "auto", language: "auto", channels: [] }
});
const C = AB.config, S = AB.settings;
let c = mk();
out.rec = C.recordings(c);
C.applyRecordings(c, { perTx: false, days: "30", gb: "0.5" });
out.recApplied = [c.outputs[0].file.per_transmission, c.outputs[0].file.max_age_days, c.outputs[0].file.max_gb];
out.recNone = C.recordings({ outputs: [{ type: "icecast" }] });
out.options = [S.options([1, 7, 30], 14), S.options([1, 7, 30], 7), S.options([0.5, 2, 10], 5)];
out.gbLabels = [0.5, 2, 10].map(S.gbLabel);
// "Watch emergency 121.500 MHz": a priority channel on 121.5 that is always recorded
c = mk();
out.emg0 = C.emergencyOn(c);
C.setEmergency(c, true, "Emergência");
const emg = c.channels.find(x => x.freq_hz === 121500000);
out.emg1 = [C.emergencyOn(c), emg.id, emg.label, emg.priority, emg.enabled, emg.spacing, emg.squelch.mode, c.outputs[0].sources.indexOf(emg.id) >= 0];
C.setEmergency(c, false, "x");
out.emg2 = [C.emergencyOn(c), c.channels.filter(x => x.freq_hz === 121500000).length, emg.enabled];
C.setEmergency(c, true, "x");
out.emg3 = [C.emergencyOn(c), c.channels.filter(x => x.freq_hz === 121500000).length];
c = mk(); C.setEmergency(c, false, "x");
out.emgOffFresh = c.channels.length;
c = mk(); c.outputs = [];
C.setEmergency(c, true, "Emergência");
out.emgCreatesRec = [c.outputs.length, c.outputs[0].id, c.outputs[0].file.dir, c.outputs[0].sources];
// transcription
c = mk();
out.tr0 = C.transcription(c);
C.applyTranscription(c, { mode: "remote", model: "small", url: " http://w:9000 ", scope: "some", channels: ["twr"] });
out.tr1 = [c.transcription.mode, c.transcription.model, c.transcription.url, c.transcription.channels];
out.tr1b = C.transcription(c);
C.applyTranscription(c, { mode: "local", model: "auto", url: "", scope: "all", channels: ["twr"] });
out.tr2 = [c.transcription.mode, c.transcription.channels, c.transcription.url];
// mixers
out.slider = [C.sliderOfGain(0), C.sliderOfGain(-6), C.sliderOfGain(-30), C.sliderOfGain(-60), C.sliderOfGain(5)];
out.gain = [C.gainOfSlider(100), C.gainOfSlider(80), C.gainOfSlider(0), C.gainOfSlider(150)];
out.roundTrip = [100, 80, 55, 0].map(v => C.sliderOfGain(C.gainOfSlider(v)));
c = mk();
const names = { twr: "Torre", app: "Controle", gnd: "Solo" };
const views = S.mixerViews(c, names);
out.view = [views[0].label, views[0].inputs.map(i => [i.name, i.vol, i.panText]), views[0].chips.map(x => [x.k, x.adv])];
const nm = S.newMixer("", ["app", "gnd"], names, ["m1"]);
out.newMixer = [nm.id, nm.label, nm.inputs];
out.newMixerNamed = S.newMixer("Torres e Controle", ["twr"], names, ["torres-e-controle"]).id;
S.dropMixer(c, "m1");
out.dropped = [c.mixers.length, c.outputs[1].sources];
console.log(JSON.stringify(out));
`

func TestSettingsRuntime(t *testing.T) {
	got := runNode(t, settingsScript)
	expect(t, got, map[string]any{
		"rec":           map[string]any{"has": true, "perTx": true, "days": 7, "gb": 2},
		"recApplied":    []any{false, 30, 0.5},
		"recNone":       map[string]any{"has": false, "perTx": true, "days": 7, "gb": 2},
		"options":       []any{[]any{1, 7, 14, 30}, []any{1, 7, 30}, []any{0.5, 2, 5, 10}},
		"gbLabels":      []any{"500 MB", "2 GB", "10 GB"},
		"emg0":          false,
		"emg1":          []any{true, "emg", "Emergência", true, true, "25k", "auto", true},
		"emg2":          []any{false, 1, false},
		"emg3":          []any{true, 1},
		"emgOffFresh":   3,
		"emgCreatesRec": []any{1, "rec", "recordings", []any{"emg"}},
		"tr0":           map[string]any{"mode": "off", "model": "auto", "language": "auto", "url": "", "scope": "all", "channels": []any{}, "kw": "", "builtin": true, "vocab": "", "correct": true},
		"tr1":           []any{"remote", "small", "http://w:9000", []any{"twr"}},
		"tr1b":          map[string]any{"mode": "remote", "model": "small", "language": "auto", "url": "http://w:9000", "scope": "some", "channels": []any{"twr"}, "kw": "", "builtin": true, "vocab": "", "correct": true},
		"tr2":           []any{"local", []any{}, ""},
		"slider":        []any{100, 80, 0, 0, 100},
		"gain":          []any{0, -6, -30, 0},
		"roundTrip":     []any{100, 80, 55, 0},
		"view":          []any{"Torre + Solo", []any{[]any{"Torre", 80, "−0,3"}, []any{"Solo", 100, "+0,3"}}, []any{[]any{"icecast", true}}},
		"newMixer":      []any{"controle-solo", "Controle + Solo", []any{map[string]any{"ch": "app", "gain_db": 0, "pan": 0}, map[string]any{"ch": "gnd", "gain_db": 0, "pan": 0}}},
		"newMixerNamed": "torres-e-controle-2",
		"dropped":       []any{0, []any{}},
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// Activity, the first-use assistant and the phone Scanner

const activityScript = b5Stub + `
AB.channels.get = id => ({ twr: { label: "Torre" } })[id] || null;
load("config.js", "activity.js", "wizard.js", "scanner.js");
const A = AB.activity;
// periods: from = an hour ago / a week ago / the viewer's midnight
const now = new Date(2026, 10, 29, 14, 32, 7).getTime();
out.range = [A.range("hour", now).from === now - 3600000, A.range("week", now).from === now - 7 * 86400000,
  new Date(A.range("today", now).from).toString().slice(16, 24), A.range("today", now).to];
// rows
const rows = A.rows([
  { id: 5, start: new Date(2026, 10, 29, 14, 31, 52).toISOString(), duration_ms: 6800, channel: "twr", level_db: -44.4, snr_db: 10.94, file: "x.wav" },
  { id: 4, start: new Date(2026, 10, 28, 9, 5, 3).toISOString(), duration_ms: 1500, channel: "gone", level_db: -51.6, snr_db: 9.8 }
], false, 5);
out.rows = rows.map(r => [r.id, r.time, r.name, r.dur, r.level, r.snr, r.file, r.playing, r.bars.length]);
out.rowDay = A.rows([{ id: 1, start: new Date(2026, 10, 28, 9, 5, 3).toISOString(), duration_ms: 1000, channel: "x" }], true)[0].time;
out.wave = [A.waveform(3).length, A.waveform(3).every(h => h >= 3 && h <= 15), JSON.stringify(A.waveform(3)) === JSON.stringify(A.waveform(3)), JSON.stringify(A.waveform(3)) !== JSON.stringify(A.waveform(4))];
out.dur = [A.dur(4100), A.dur(45000), A.dur(12 * 60000), A.dur(107 * 60000), A.dur(60 * 60000), A.dur(0)];
// busy-hours map: opacity 0.08 .. 0.98 by count, one label + 24 cells per channel
const cells = A.heat({ hours: { twr: [0, 0, 4, 2].concat(new Array(20).fill(0)), app: new Array(24).fill(0) } }, [{ id: "twr", name: "Torre" }, { id: "app", name: "Controle" }, { id: "emg", name: "Emergência" }]);
out.heatShape = [cells.length, cells.filter(c => c.lbl).map(c => c.text)];
out.heatOpacity = [cells[1].style, cells[3].style, cells[4].style, cells[3].title, cells[26].style, cells[51].style];
out.heatEmpty = A.heat(null, [{ id: "a", name: "A" }])[1].style;
// first-use assistant
const W = AB.wizard;
out.open = [W.shouldOpen(0, false, false), W.shouldOpen(0, true, false), W.shouldOpen(3, false, false), W.shouldOpen(3, true, true)];
const sum = W.summary({
  configured: [{ id: "rtl-1", driver: "rtlsdr", serial: "1" }, { id: "tcp", driver: "rtltcp", url: "rtl_tcp://h:1" }],
  detected: [{ key: "rtlsdr:1", driver: "rtlsdr", id: "rtl-1", serial: "1", name: "A", state: "running" },
    { key: "rtlsdr:2", driver: "rtlsdr", id: "rtl-2", serial: "2", name: "B", state: "detected" },
    { key: "rtlsdr:3", driver: "rtlsdr", id: "rtl-3", serial: "3", name: "C", state: "busy", owner: "dump1090", external: true }]
});
out.sum = [sum.count, sum.usable.map(u => u.id), sum.free.map(u => u.id), sum.held.map(u => u.id), sum.extra.map(c => c.id)];
const none = W.summary({ configured: [], detected: [] });
out.sumNone = [none.count, none.free.length, none.held.length];
// phone scanner
const S = AB.scanner;
out.step = [S.step(["a", "b", "c"], "a", 1), S.step(["a", "b", "c"], "c", 1), S.step(["a", "b", "c"], "a", -1), S.step(["a", "b", "c"], null, 1), S.step(["a", "b", "c"], null, -1), S.step([], "a", 1)];
out.now = [S.now([{ id: "a", open: false }, { id: "b", open: true }, { id: "c", open: true }]).id, S.now([{ id: "a", open: false }])];
console.log(JSON.stringify(out));
`

func TestActivityWizardScannerRuntime(t *testing.T) {
	got := runNode(t, activityScript)
	expect(t, got, map[string]any{
		"range": []any{true, true, "00:00:00", 0},
		"rows": []any{[]any{5, "14:31:52", "Torre", "6,8 s", "-44 dBFS", "10,9 dB", true, true, 18},
			[]any{4, "09:05:03", "gone", "1,5 s", "-52 dBFS", "9,8 dB", false, false, 0}},
		"rowDay":      "28/11 09:05:03",
		"wave":        []any{18, true, true, true},
		"dur":         []any{"4,1 s", "45,0 s", "12 min", "1 h 47 min", "1 h 0 min", "0,0 s"},
		"heatShape":   []any{75, []any{"Torre", "Controle", "Emergência"}},
		"heatOpacity": []any{"opacity:0.08", "opacity:0.98", "opacity:0.53", "Torre · 2 h · 4", "opacity:0.08", "opacity:0.08"},
		"heatEmpty":   "opacity:0.08",
		"open":        []any{true, false, false, true},
		"sum":         []any{3, []any{"rtl-1", "rtl-2"}, []any{"rtl-2"}, []any{"rtl-3"}, []any{"tcp"}},
		"sumNone":     []any{0, 0, 0},
		"step":        []any{"b", "a", "c", "a", "c", nil},
		"now":         []any{"b", nil},
	})
}

// The markup of the five screens: nothing advanced shows without the switch, every dynamic block is an Alpine component, and the
// phone layout and the assistant exist.
func TestB5Markup(t *testing.T) {
	files := readAll(t)
	html := files["index.html"]
	for _, want := range []string{`x-data="abActivity"`, `x-data="abDevices"`, `x-data="abSettings"`, `x-data="abWizard"`, `x-data="abScanner"`,
		`class="heat" id="heat"`, `class="phone scanner"`, `id="fch"`, `id="fper"`, `id="rurl"`, `id="actTable"`, `class="steps"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, src := range []string{"js/config.js", "js/activity.js", "js/devices.js", "js/settings.js", "js/wizard.js", "js/scanner.js"} {
		if !strings.Contains(html, `<script src="`+src+`" defer></script>`) {
			t.Errorf("index.html does not load %s", src)
		}
		if _, ok := files[src]; !ok {
			t.Errorf("%s is not embedded", src)
		}
	}
	// advanced-only fields and columns carry the adv class (hidden unless the switch is on)
	for _, want := range []string{`<div class="field adv"><label :for="'sr-' + c.id"`, `<div class="field adv"><label :for="'lna-' + c.id"`,
		`<div class="field adv"><label for="tr3"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks the advanced marker %s", want)
		}
	}
	css := files["css/airband.css"]
	for _, want := range []string{".field.adv{display:none}", ".scanner{display:none}", "#p-listen.wizard > :not(.wizard-box){display:none!important}"} {
		if !strings.Contains(css, want) {
			t.Errorf("airband.css lacks %s", want)
		}
	}
	// the phone layout swaps the spectrum and the cards for the Scanner below 560 px
	i := strings.Index(css, "@media (max-width:560px){")
	if i < 0 || !strings.Contains(css[i:], ".scanner{display:flex}") || !strings.Contains(css[i:], "#p-listen > .spec-wrap{order:-1") {
		t.Error("the 560 px rule does not show the Scanner under a compact spectrum")
	}
}

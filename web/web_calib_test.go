package web

import (
	"strings"
	"testing"
)

// The "Smart gain" and "Follow frequency drift" switches on the dongle card (absent = on, only "off" is written, each
// only where it applies), their state lines, and the calibration bar's request and result helpers.

const calibScript = b5Stub + `
load("freq.js", "config.js", "devices.js", "levels.js", "ui.js");
const cfg = { scan: { dwell_ms: 120, max_hold_s: 30 } };
const body = {
  configured: [
    { id: "rtl-1", driver: "rtlsdr", serial: "0001", enabled: true, sample_rate: 0, gain: "auto", ppm: 2, bias_tee: false },
    { id: "rtl-2", driver: "rtlsdr", serial: "0002", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false, smart_gain: false, ppm_tracking: false },
    { id: "air-1", driver: "airspy", serial: "a1", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false },
    { id: "file", driver: "iqfile", url: "/x.cu8", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false }
  ],
  metrics: [{ id: "rtl-1", state: "running", mode: "fixed", centre_hz: 118825000, dropped: 0, gaps: 0,
    gain: { mode: "smart", db: 28, steps: 3 }, ppm: { applied: 3, tracking: true, drift_ppm: 0.2, measured_ppm: -0.45, offset: 1, observations: 12 } }],
  detected: []
};
const cards = AB.devices.build(body, { windows: [], devices: [] }, cfg);
out.smartShown = cards.map(c => c.smartShown);
out.trackShown = cards.map(c => c.trackShown);
out.running = cards.map(c => c.running);
out.form = body.configured.map(d => { const f = AB.devices.formOf(d); return [f.smart, f.track]; });
out.kv = cards[0].kv.map(r => r.k + "=" + r.v).filter(s => s.indexOf("_now") > 0);
const c = JSON.parse(JSON.stringify({ devices: body.configured, scan: cfg.scan }));
const f = (on) => ({ gain: "auto", gainDb: "", ppm: "0", rate: "0", bias: false, iq: true, smart: on, track: on });
AB.devices.applyForm(c, { id: "rtl-1", isScan: false, bias: { disabled: false }, f: f(false) });
AB.devices.applyForm(c, { id: "rtl-2", isScan: false, bias: { disabled: false }, f: f(true) });
AB.devices.applyForm(c, { id: "air-1", isScan: false, bias: { disabled: false }, f: f(false) });
out.applied = c.devices.slice(0, 3).map(d => [d.smart_gain === undefined ? "absent" : d.smart_gain, d.ppm_tracking === undefined ? "absent" : d.ppm_tracking]);
out.body = [AB.calib.body("127.250", 127251000, "rtl-1"), AB.calib.body("127.25", 127400000, ""), AB.calib.body("abc", 0, "x")];
out.summary = AB.calib.summary({ device: "rtl-1", offset_hz: 325, error_ppm: 2.55, snr_db: 41.2, ppm_before: 1, ppm: -2, can_apply: false });
console.log(JSON.stringify(out));
`

func TestCalibrationAndAutoSwitchesRuntime(t *testing.T) {
	got := runNode(t, calibScript)
	expect(t, got, map[string]any{
		"smartShown": []any{true, true, false, false},
		"trackShown": []any{true, true, true, false},
		"running":    []any{true, false, false, false},
		"form":       []any{[]any{true, true}, []any{false, false}, []any{true, true}, []any{true, true}},
		"kv": []any{`dev.kv_gain_now=dev.gain_now{"db":"28","n":3}`,
			`dev.kv_ppm_now=dev.ppm_now{"ppm":3,"drift":"-0,45"}`},
		"applied": []any{[]any{false, false}, []any{"absent", "absent"}, []any{"absent", false}},
		"body": []any{
			map[string]any{"nominal_hz": 127250000.0, "device": "rtl-1", "near_hz": 127251000.0},
			map[string]any{"nominal_hz": 127250000.0},
			map[string]any{"err": "freq"}},
		"summary": `cal.result{"hz":"+325","err":"+2,55","ppm":-2,"before":1,"snr":"41"} cal.no_apply`,
	})
}

func TestCalibrationMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`x-data="abCalib"`, `@ab:calibrate.document="open($event.detail)"`, `@click="calibrate(c)"`,
		`:id="'sg-' + c.id"`, `:id="'pt-' + c.id"`, `x-show="c.smartShown"`, `x-show="c.trackShown"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, id := range []string{`:id="'sg-' + c.id"`, `:id="'pt-' + c.id"`} {
		i := strings.Index(html, id)
		if i < 0 {
			continue
		}
		if div := html[strings.LastIndex(html[:i], "<div"):i]; !strings.Contains(div, `class="opt adv"`) {
			t.Errorf("%s is not an Advanced switch: %s", id, div)
		}
	}
	if strings.Contains(html, "dev.calibrate_soon") {
		t.Error("the calibrate button still says it arrives later")
	}
}

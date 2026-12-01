package web

import (
	"strings"
	"testing"
)

// the "Correct IQ" switch on the dongle card (absent = on; only "off" is written; never for Airspy) and the measured
// centre offset among the card's key-values.

const iqScript = b5Stub + `
load("config.js", "devices.js");
const cfg = { scan: { dwell_ms: 120, max_hold_s: 30 } };
const body = {
  configured: [
    { id: "rtl-1", driver: "rtlsdr", serial: "0001", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false },
    { id: "rtl-2", driver: "rtlsdr", serial: "0002", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false, iq_correction: false },
    { id: "air-1", driver: "airspy", serial: "a1", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false }
  ],
  metrics: [{ id: "rtl-1", state: "running", mode: "fixed", centre_hz: 118825000, dropped: 0, gaps: 0, iq: { on: true, dc_dbfs: -41.6, gain_ratio: 1.01, phase_deg: 0.4 } }],
  detected: []
};
const cards = AB.devices.build(body, { windows: [], devices: [] }, cfg);
out.shown = cards.map(c => c.iqShown);
out.form = body.configured.map(d => AB.devices.formOf(d).iq);
out.kv = cards[0].kv.map(r => r.k + "=" + r.v);
const c = JSON.parse(JSON.stringify({ devices: body.configured, scan: cfg.scan }));
const f = (iq) => ({ gain: "auto", gainDb: "", ppm: "0", rate: "0", bias: false, iq: iq });
AB.devices.applyForm(c, { id: "rtl-1", isScan: false, bias: { disabled: false }, f: f(false) });
AB.devices.applyForm(c, { id: "rtl-2", isScan: false, bias: { disabled: false }, f: f(true) });
AB.devices.applyForm(c, { id: "air-1", isScan: false, bias: { disabled: false }, f: f(false) });
out.applied = c.devices.map(d => d.iq_correction === undefined ? "absent" : d.iq_correction);
console.log(JSON.stringify(out));
`

func TestIQCorrectionSwitchRuntime(t *testing.T) {
	got := runNode(t, iqScript)
	expect(t, got, map[string]any{
		"shown":   []any{true, true, false},
		"form":    []any{true, false, true},
		"kv":      []any{"dev.kv_serial=0001", "dev.kv_centre=118,825 MHz", "dev.kv_lost=0", "dev.kv_dc=-42 dBFS"},
		"applied": []any{false, "absent", "absent"},
	})
}

func TestIQCorrectionSwitchMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	i := strings.Index(html, `:id="'iq-' + c.id"`)
	if i < 0 {
		t.Fatal("no Correct IQ switch in index.html")
	}
	block := html[strings.LastIndex(html[:i], "<div"):]
	block = block[:strings.Index(block, "</div>")]
	for _, want := range []string{`x-show="c.iqShown"`, `:checked="c.f.iq"`, `dev.iq'`, `class="hint"`, `dev.iq_hint`} {
		if !strings.Contains(block, want) {
			t.Errorf("Correct IQ switch lacks %s: %s", want, block)
		}
	}
	for _, lang := range locales {
		m := loadLocale(t, lang)
		for _, k := range []string{"dev.iq", "dev.iq_hint", "dev.kv_dc"} {
			if m[k] == "" {
				t.Errorf("%s: missing %s", lang, k)
			}
		}
	}
}

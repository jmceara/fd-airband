package web

import (
	"strings"
	"testing"
)

// Remote receivers on the Devices tab: the "Test the connection" answer, the span and network rows of a remote card,
// the slow-network pill and the masking of credentials in a shown address.
const remoteScript = b5Stub + `
load("config.js", "devices.js");
const D = AB.devices;
const caps = { bias_tee: false, bias_tee_locked: false, bias_tee_read: false, auto_gain: false, ppm: false, remote: true, max_span_hz: 750000 };
const body = {
  configured: [
    { id: "spy", driver: "spyserver", url: "spyserver://spy.example:5555", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false },
    { id: "sr", driver: "soapy", url: "soapy://remote=op:pw42@sdr.lan,remote:password=x9", enabled: true, sample_rate: 0, gain: "auto", ppm: 0, bias_tee: false }
  ],
  metrics: [
    { id: "spy", state: "running", mode: "fixed", centre_hz: 118850000, dropped: 0, gaps: 4, caps: caps,
      link: { ready: true, need_mbps: 24, got_mbps: 18.25, share: 0.76, lost: 4, slow: true } },
    { id: "sr", state: "running", mode: "fixed", centre_hz: 127000000, dropped: 0, gaps: 0, caps: Object.assign({}, caps, { max_span_hz: 2400000 }),
      link: { ready: false } }
  ],
  detected: []
};
const cards = D.build(body, null, { scan: { dwell_ms: 120, max_hold_s: 30 } });
out.pills = cards.map(c => [c.pillCls, c.pillText]);
out.kvSpy = cards[0].kv.map(r => r.k + "=" + r.v);
out.kvSr = cards[1].kv.map(r => r.k + "=" + r.v);
out.mask = [D.maskUrl("rtl_tcp://u:secret@h:1234"), D.maskUrl("rtl_tcp://192.0.2.20:1234"), D.maskUrl("soapy://remote=h,remote:apikey=z")];
const ok = D.testView({ url: "spyserver://spy.example:5555", driver: "spyserver", name: "SpyServer spy.example:5555", tuner: "Airspy Mini",
  freq_min_hz: 24000000, freq_max_hz: 1800000000, rate: 750000, format: "cs16", span_hz: 750000, need_mbps: 24, measured: true,
  measured_mbps: 23.5, sustains: true, read_only: true });
out.ok = [ok.cls, ok.text, ok.rows.map(r => r.k + "=" + r.v)];
const slow = D.testView({ name: "rtl_tcp h:1234", rate: 2048000, format: "cu8", span_hz: 2048000, need_mbps: 32.768, measured: true, measured_mbps: 10, sustains: false });
out.slow = [slow.cls, slow.text];
const none = D.testView({ name: "rtl_tcp h:1234", rate: 2048000, format: "cu8", need_mbps: 32.768, measured: false });
out.none = [none.cls, none.text, none.rows[none.rows.length - 1].v];
console.log(JSON.stringify(out));
`

func TestRemoteDevicesRuntime(t *testing.T) {
	got := runNode(t, remoteScript)
	expect(t, got, map[string]any{
		"pills": []any{[]any{"warn", "dev.st_slow"}, []any{"ok", "dev.st_live"}},
		"kvSpy": []any{"dev.kv_addr=spyserver://spy.example:5555", "dev.kv_centre=118,850 MHz", "dev.kv_lost=4",
			"dev.kv_span=750 kHz", `dev.kv_link=dev.link_val{"got":"18,3","need":"24,0"}`},
		"kvSr": []any{"dev.kv_addr=soapy://remote=op:***@sdr.lan,remote:password=***", "dev.kv_centre=127,000 MHz", "dev.kv_lost=0",
			"dev.kv_span=2,4 MHz"},
		"mask": []any{"rtl_tcp://u:***@h:1234", "rtl_tcp://192.0.2.20:1234", "soapy://remote=h,remote:apikey=***"},
		"ok": []any{"ok", "dev.test_ok", []any{"dev.kv_model=SpyServer spy.example:5555 · Airspy Mini", "dev.kv_control=dev.read_only",
			"dev.kv_range=24–1800 MHz", "dev.kv_stream=0,75 MS/s · cs16", "dev.kv_span=750 kHz", `dev.kv_link=dev.link_val{"got":"23,5","need":"24,0"}`}},
		"slow": []any{"warn", "dev.test_slow"},
		"none": []any{"", "dev.test_connected", `dev.link_need{"need":"32,8"}`},
	})
}

// The add card's test button is live (it was a disabled placeholder before) and shows the answer's rows.
func TestRemoteTestButtonMarkup(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`@click="testRemote()"`, `:disabled="testing || !url"`, `x-for="r in (tres ? tres.rows : [])"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Contains(html, "dev.test_soon") {
		t.Error("the placeholder title is still there")
	}
}

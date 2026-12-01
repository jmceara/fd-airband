package web

import (
	"strings"
	"testing"
)

// "Use them" on a real receiver failed with "undefined: undefined" — the Soapy unit's driver id
// ("soapy:driver=rtlsdr,serial=00000001") was copied as the config id, which the validator rejects.
const claimIDScript = b5Stub + `
load("config.js");
const ids = /^[a-z0-9][a-z0-9_-]{0,31}$/;
const soapy = { id: "soapy:driver=hackrf,serial=0000000000000000a06063c8234e925f", driver: "soapy", serial: "0000000000000000a06063c8234e925f" };
const s = AB.config.claimDevice(soapy, []);
out.soapyValid = ids.test(s.id);
out.soapyURL = s.url;
out.soapySame = AB.config.sameUnit(s, soapy);
out.rtl = AB.config.claimDevice({ id: "rtl-00000001", driver: "rtlsdr", serial: "00000001" }, []).id;
out.rtlTaken = AB.config.claimDevice({ id: "rtl-00000001", driver: "rtlsdr", serial: "00000001" }, ["rtl-00000001"]).id;
out.noURLForNative = AB.config.claimDevice({ id: "rtl-1", driver: "rtlsdr" }, []).url === undefined;
console.log(JSON.stringify(out));
`

func TestClaimDevice_RegressionSoapyIDIsAValidConfigID(t *testing.T) {
	got := runNode(t, claimIDScript)
	expect(t, got, map[string]any{
		"soapyValid":     true,
		"soapyURL":       "soapy:driver=hackrf,serial=0000000000000000a06063c8234e925f",
		"soapySame":      true,
		"rtl":            "rtl-00000001",
		"rtlTaken":       "rtl-00000001-2",
		"noURLForNative": true,
	})
}

const serialScript = b5Stub + `
load("config.js", "devices.js");
out.next = AB.devices.nextSerial([{ serial: "00000001" }, { serial: "00000001" }, { serial: "00000002" }]);
out.nextEmpty = AB.devices.nextSerial([]);
const body = { configured: [], metrics: [], detected: [
  { key: "rtlsdr:00000001", driver: "rtlsdr", id: "rtl-00000001", serial: "00000001", duplicate: true, state: "detected" },
  { key: "rtlsdr:00000001#2", driver: "rtlsdr", id: "rtl-00000001", serial: "00000001", duplicate: true, state: "detected" },
  { key: "rtlsdr:00000009", driver: "rtlsdr", id: "rtl-00000009", serial: "00000009", state: "detected" },
  { key: "airspy:abc", driver: "airspy", id: "airspy-abc", serial: "abc", state: "detected" },
  { key: "rtlsdr:00000003", driver: "rtlsdr", id: "rtl-00000003", serial: "00000003", state: "busy", external: true, owner: "dump1090" } ] };
const cards = AB.devices.build(body, null, { devices: [], scan: { dwell_ms: 120, max_hold_s: 30 } });
out.kinds = cards.map(c => c.kind);
out.canSerial = cards.map(c => !!c.canSerial);
console.log(JSON.stringify(out));
`

// The "own serial" form shows on free and duplicate RTL-SDR cards only (never on one another program holds, never on
// other hardware), with a suggestion no listed dongle has.
func TestDeviceSerialForm(t *testing.T) {
	got := runNode(t, serialScript)
	expect(t, got, map[string]any{
		"next":      "00000003",
		"nextEmpty": "00000002",
		"kinds":     []any{"dup", "dup", "free", "free", "held"},
		"canSerial": []any{true, true, true, false, false},
	})
	html := readAll(t)["index.html"]
	for _, s := range []string{`@click="writeSerial(c)"`, `x-if="c.canSerial && c.f"`, `$t('dev.sn_confirm')`} {
		if !strings.Contains(html, s) {
			t.Errorf("index.html lacks %s", s)
		}
	}
}

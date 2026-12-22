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
const body = { configured: [{ id: "d1", driver: "rtlsdr", serial: "00000007", enabled: true }, { id: "d2", driver: "airspy", serial: "abc", enabled: true }], metrics: [], detected: [
  { key: "rtlsdr:00000007", driver: "rtlsdr", id: "rtl-00000007", serial: "00000007", index: 0, name: "Realtek X", state: "running" },
  { key: "airspy:abc", driver: "airspy", id: "airspy-abc", serial: "abc", index: 0, state: "running" },
  { key: "rtlsdr:00000001", driver: "rtlsdr", id: "rtl-00000001", serial: "00000001", index: 1, duplicate: true, state: "detected" },
  { key: "rtlsdr:00000001#2", driver: "rtlsdr", id: "rtl-00000001", serial: "00000001", index: 2, duplicate: true, state: "detected" },
  { key: "rtlsdr:00000009", driver: "rtlsdr", id: "rtl-00000009", serial: "00000009", index: 3, state: "detected" },
  { key: "airspy:zzz", driver: "airspy", id: "airspy-zzz", serial: "zzz", state: "detected" },
  { key: "rtlsdr:00000003", driver: "rtlsdr", id: "rtl-00000003", serial: "00000003", index: 4, state: "busy", external: true, owner: "dump1090" } ] };
const cards = AB.devices.build(body, null, { devices: body.configured, scan: { dwell_ms: 120, max_hold_s: 30 } });
out.kinds = cards.map(c => c.kind);
out.canSerial = cards.map(c => !!c.canSerial);
out.ident = cards.filter(c => c.ident).map(c => c.ident.index + ":" + c.ident.serial);
console.log(JSON.stringify(out));
`

// Renaming is offered on every RTL-SDR card (configured, free, ambiguous, or held by another program: the server
// refuses a busy one and says who holds it), never on other hardware, always with the index and serial the server needs.
func TestDeviceRenameButton(t *testing.T) {
	got := runNode(t, serialScript)
	expect(t, got, map[string]any{
		"kinds":     []any{"cfg", "cfg", "dup", "dup", "free", "free", "held"},
		"canSerial": []any{true, false, true, true, true, false, true},
		"ident":     []any{"0:00000007", "1:00000001", "2:00000001", "3:00000009", "4:00000003"},
	})
	html := readAll(t)["index.html"]
	for _, s := range []string{`@click="rename(c)"`, `x-show="c.canSerial"`, `js/identity.js`, `!ident.available`, `$t('identity.hint_'`} {
		if !strings.Contains(html, s) {
			t.Errorf("index.html lacks %s", s)
		}
	}
	for _, gone := range []string{`writeSerial`, `dev.sn_confirm`} {
		if strings.Contains(html, gone) {
			t.Errorf("index.html still has the old serial form: %s", gone)
		}
	}
}

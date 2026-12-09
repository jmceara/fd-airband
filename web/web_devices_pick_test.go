package web

import (
	"io/fs"
	"strings"
	"testing"
)

// Devices without typing: the free dongle recommended instead of a held one (a VHF/UHF one first, never one in use,
// held, ambiguous, failing or configured), and the remote address built from the chosen type (a pasted scheme is
// dropped), so the operator never types a serial or a scheme.
const devicesPickScript = b5Stub + `
load("config.js", "devices.js");
const D = AB.devices;
const body = {
  configured: [{ id: "dongle1", driver: "rtlsdr", serial: "00000101" }],
  detected: [
    { key: "rtlsdr:00000101", driver: "rtlsdr", id: "0", serial: "00000101", state: "running" },
    { key: "rtlsdr:00000102", driver: "rtlsdr", id: "1", serial: "00000102", state: "busy", owner: "datalink" },
    { key: "rtlsdr:00000103", driver: "rtlsdr", id: "2", serial: "00000103", state: "busy", owner: "dump1090", external: true },
    { key: "airspyhf:3A2F", driver: "airspyhf", id: "hf0", serial: "3A2F", state: "detected" },
    { key: "rtlsdr:00000001", driver: "rtlsdr", id: "3", serial: "00000001", state: "detected", duplicate: true },
    { key: "rtlsdr:00000104", driver: "rtlsdr", id: "4", serial: "00000104", state: "detected", err: "usb error" },
    { key: "rtlsdr:00000105", driver: "rtlsdr", id: "5", serial: "00000105", name: "RTL-SDR Blog V3", state: "detected" }
  ]
};
out.rec = D.recommend(body).key;
body.configured.push({ id: "dongle2", driver: "rtlsdr", serial: "00000105" });
out.recHF = D.recommend(body).key;
body.configured.push({ id: "hf", driver: "airspyhf", serial: "3A2F" });
out.recNone = D.recommend(body);
out.urls = [D.remoteUrl("rtltcp", " 192.0.2.20:1234 "), D.remoteUrl("rtltcp", "rtl_tcp://192.0.2.20:1234"), D.remoteUrl("soapy", "soapy://remote=192.0.2.30"),
  D.remoteUrl("sdrpp", "192.0.2.40:5259"), D.remoteUrl("spyserver", ""), D.remoteUrl("nope", "x:1")];
out.added = AB.config.remoteDevice(D.remoteUrl("spyserver", "spy.example:5555"), []).driver;
out.types = D.REMOTE_TYPES.map(t => t.k);
console.log(JSON.stringify(out));
`

func TestDevicesRecommendAndRemoteTypes(t *testing.T) {
	got := runNode(t, devicesPickScript)
	expect(t, got, map[string]any{
		"rec":     "rtlsdr:00000105",
		"recHF":   "airspyhf:3A2F",
		"recNone": nil,
		"urls":    []string{"rtl_tcp://192.0.2.20:1234", "rtl_tcp://192.0.2.20:1234", "soapy://remote=192.0.2.30", "sdrpp://192.0.2.40:5259", "", ""},
		"added":   "spyserver",
		"types":   []string{"rtltcp", "spyserver", "soapy", "sdrpp"},
	})
}

// The page: a Refresh button always at the top, the address field only after a remote type is chosen, a held dongle
// offers the dialog that names a free one, and the dialog itself exists.
func TestDevicesPageHasRefreshTypesAndDialog(t *testing.T) {
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, want := range []string{`id="devRescan" @click="rescan()"`, `<template x-if="rt"><div class="stack">`, `@click="askHeld(c)"`, `id="askDlg"`, `src="js/ask.js"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	if strings.Contains(html, `placeholder="rtl_tcp://`) {
		t.Error("the scheme must not be typed: the type is chosen first")
	}
}

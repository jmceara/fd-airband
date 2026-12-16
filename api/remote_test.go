package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/remote/registry"
)

// fakeProber answers like a receiver without any network; it records what it was asked.
type fakeProber struct {
	mu   sync.Mutex
	urls []string
	rep  registry.Report
	err  error
}

func (f *fakeProber) Probe(_ context.Context, s string, o registry.ProbeOptions) (registry.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.urls = append(f.urls, s)
	if o.Measure <= 0 {
		return registry.Report{}, fmt.Errorf("the link was not measured")
	}
	return f.rep, f.err
}

func TestHTTP_RemoteTest(t *testing.T) {
	fp := &fakeProber{rep: registry.Report{URL: "spyserver://spy.example:5555", Driver: "spyserver",
		Info: driver.Info{Name: "SpyServer spy.example:5555", Tuner: "Airspy Mini"},
		Caps: driver.Capabilities{FreqMinHz: 24_000_000, FreqMaxHz: 1_800_000_000, SampleRates: []int{3_000_000, 1_500_000, 750_000}},
		Rate: 750_000, Format: driver.FormatCS16, SpanHz: 750_000, NeedMbps: 24, Measured: true, MeasuredMbps: 23.5, Sustains: true, ReadOnly: true}}
	r := newRig(t, rigOpts{remote: fp})
	var a remoteTestAnswer
	r.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "spyserver://spy.example"}, http.StatusOK).json(t, &a)
	if a.Tuner != "Airspy Mini" || a.SpanHz != 750_000 || a.Format != "cs16" || !a.Sustains || !a.ReadOnly || len(a.SampleRates) != 3 {
		t.Fatalf("answer %+v", a)
	}
	r.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "ftp://x"}, http.StatusUnprocessableEntity)

	fp.err = fmt.Errorf("%w: soapy: SoapySDRDevice_make(driver=remote,remote=tcp://op:pw42@h:55132): refused", driver.ErrNotFound)
	got := r.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "soapy://remote=op:pw42@h"}, http.StatusBadGateway)
	if strings.Contains(string(got.body), "pw42") {
		t.Fatalf("the answer quotes the password: %s", got.body)
	}
	fp.err = driver.Unavailable("SDR++ Server is not supported yet")
	r.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "sdrpp://h"}, http.StatusUnprocessableEntity)
	fp.err = fmt.Errorf("%w: no room", driver.ErrBusy)
	r.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "spyserver://h"}, http.StatusConflict)
}

// A receiver already in use here is not opened a second time (rtl_tcp serves one client).
func TestHTTP_RemoteTestInUse(t *testing.T) {
	c := config.Default()
	c.Devices = []config.Device{{ID: "net", Driver: "rtltcp", URL: "rtl_tcp://192.0.2.20", Gain: "auto", Enabled: true}}
	fp := &fakeProber{}
	r := newRig(t, rigOpts{remote: fp, initial: c})
	r.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "rtl_tcp://192.0.2.20:1234"}, http.StatusConflict)
	if len(fp.urls) != 0 {
		t.Fatalf("probed %v", fp.urls)
	}
	r2 := newRig(t, rigOpts{})
	r2.expect(http.MethodPost, "devices/remote/test", map[string]string{"url": "rtl_tcp://h"}, http.StatusServiceUnavailable)
}

package api

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/internal/siggen"
	"github.com/jmceara/fd-sdr/driver/iqfile"
)

// writeCarrierIQ writes a 2 s looping capture with a steady AM carrier at offsetHz from the centre (whole cycles per
// loop, so the loop has no phase jump).
func writeCarrierIQ(t *testing.T, offsetHz float64) string {
	t.Helper()
	path := filepath.Join(testtmp.Dir(t), "carrier.cu8")
	n := iqRate * 2
	x := make([]complex64, n)
	g := siggen.New(iqRate, 5)
	g.Noise(x, -30)
	g.AM(x, offsetHz, 1000, 0.5, 0.1, 0, 0)
	buf := make([]byte, 2*n)
	q := func(v float32) byte { return byte(min(max(math.Round(float64(v)*127.5+127.5), 0), 255)) }
	for i, v := range x {
		buf[2*i], buf[2*i+1] = q(real(v)), q(imag(v))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := iqfile.WriteSidecar(iqfile.SidecarPath(path), iqfile.Sidecar{CenterHz: iqCentre, Rate: iqRate, Format: "cu8"}); err != nil {
		t.Fatal(err)
	}
	return path
}

// POST calibrate/ppm: the carrier of a known frequency shows 300 Hz high (2.54 ppm at 118.125 MHz); the answer gives
// the error and the correction that cancels it. An IQ file takes no correction, so apply is refused.
func TestHTTP_CalibratePPM(t *testing.T) {
	const nominal = iqCentre + 25_000
	r := newRig(t, rigOpts{iq: writeCarrierIQ(t, 25_300)})
	var a calibrateAnswer
	r.expect("POST", "calibrate/ppm", map[string]any{"nominal_hz": nominal}, http.StatusOK).json(t, &a)
	want := 300.0 / nominal * 1e6
	if a.Device != "file" || math.Abs(a.ErrorPPM-want) >= 0.2 || math.Abs(a.OffsetHz-300) > 25 || a.PPMBefore != 0 ||
		a.PPM != -3 || a.CanApply || a.Applied || a.SNRDB < 30 {
		t.Fatalf("answer %+v (want error %.2f ppm)", a, want)
	}
	var eb errorBody
	r.expect("POST", "calibrate/ppm", map[string]any{"device": "file", "nominal_hz": nominal, "apply": true}, http.StatusConflict).json(t, &eb)
	if eb.Error != "ppm_unsupported" {
		t.Fatalf("apply on an IQ file: %+v", eb)
	}
	for _, c := range []struct {
		body any
		code int
		err  string
	}{
		{map[string]any{"nominal_hz": 0}, http.StatusBadRequest, "bad_frequency"},
		{map[string]any{"nominal_hz": nominal, "near_hz": nominal + 60_000}, http.StatusBadRequest, "bad_frequency"},
		{map[string]any{"nominal_hz": nominal, "span_hz": 50_000}, http.StatusBadRequest, "bad_span"},
		{map[string]any{"nominal_hz": nominal, "bogus": 1}, http.StatusBadRequest, "bad_json"},
		{map[string]any{"device": "nope", "nominal_hz": nominal}, http.StatusConflict, "not_running"},
		{map[string]any{"nominal_hz": iqCentre + 120_000}, http.StatusConflict, "not_tuned"},
		{map[string]any{"nominal_hz": iqCentre - 60_000}, http.StatusUnprocessableEntity, "no_carrier"},
	} {
		var eb errorBody
		r.expect("POST", "calibrate/ppm", c.body, c.code).json(t, &eb)
		if eb.Error != c.err || eb.Message == "" {
			t.Errorf("%v: %+v", c.body, eb)
		}
	}
}

func TestHTTP_CalibratePPMNeedsDeviceWhenNoneRuns(t *testing.T) {
	r := newRig(t, rigOpts{})
	var eb errorBody
	r.expect("POST", "calibrate/ppm", map[string]any{"nominal_hz": 118_000_000}, http.StatusBadRequest).json(t, &eb)
	if eb.Error != "device_required" {
		t.Fatalf("%+v", eb)
	}
}

// setDevicePPM writes the configured correction of one device; an unknown device is a 404.
func TestSetDevicePPM(t *testing.T) {
	init := config.Default()
	init.Devices = []config.Device{{ID: "rtl0", Driver: "rtlsdr", Serial: "00000001", Enabled: true, Gain: "auto"}}
	s := NewConfigStore("", init, nil)
	c, err := setDevicePPM(s, "rtl0", -3)
	if err != nil || c.Devices[0].PPM != -3 || s.Current().Devices[0].PPM != -3 {
		t.Fatalf("%v %+v", err, c)
	}
	if _, err := setDevicePPM(s, "nope", 1); err == nil {
		t.Fatal("unknown device accepted")
	}
}

// The events socket carries the smart-gain steps and the drift-tracking moves.
func TestEventToFrame_GainAndPPM(t *testing.T) {
	f, ok := eventToFrame(engine.Event{Kind: engine.EventGain, Device: "rtl0", ValueDB: 28.04, State: "clip"})
	if !ok || f.T != "gain" || f.Dev != "rtl0" || *f.DB != 28 || f.Why != "clip" {
		t.Fatalf("gain %+v", f)
	}
	f, ok = eventToFrame(engine.Event{Kind: engine.EventPPM, Device: "rtl0", PPM: 3, ValueDB: 0.014})
	if !ok || f.T != "ppm" || *f.PPM != 3 || *f.Drift != 0.01 {
		t.Fatalf("ppm %+v", f)
	}
}

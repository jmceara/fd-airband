package app

import (
	"context"
	"encoding/json"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/internal/siggen"
	"github.com/jmceara/fd-airband/watch"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/iqfile"
)

const (
	guardRate   = 256_000
	guardCentre = 121_475_000 // the guard frequency is 25 kHz above
)

// writeGuardIQ writes a looping 4 s capture with a 1.5 s AM transmission on
// 121.500 MHz starting at 1 s.
func writeGuardIQ(t *testing.T) string {
	t.Helper()
	path := filepath.Join(testtmp.Dir(t), "guard.cu8")
	n := guardRate * 4
	x := make([]complex64, n)
	g := siggen.New(guardRate, 7)
	g.Noise(x, -30)
	g.AM(x[guardRate:guardRate*5/2], 25_000, 1000, 0.6, 0.05, 0, 0)
	buf := make([]byte, 2*n)
	q := func(v float32) byte { return byte(min(max(math.Round(float64(v)*127.5+127.5), 0), 255)) }
	for i, v := range x {
		buf[2*i], buf[2*i+1] = q(real(v)), q(imag(v))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := iqfile.WriteSidecar(iqfile.SidecarPath(path), iqfile.Sidecar{CenterHz: guardCentre, Rate: guardRate, Format: "cu8"}); err != nil {
		t.Fatal(err)
	}
	return path
}

type fakeAircraft struct{}

func (fakeAircraft) Aircraft() []watch.Aircraft {
	alt := func(v int) *int { return &v }
	return []watch.Aircraft{
		{Hex: "e48abc", Callsign: "GLO1234", Lat: -23.40, Lon: -46.47, AltFt: alt(3000)},
		{Hex: "e49001", Callsign: "PTABC", Lat: -23.45, Lon: -46.47, AltFt: alt(800)},
		{Hex: "e40000", Callsign: "FAR1", Lat: -20.0, Lon: -46.47, AltFt: alt(500)},
	}
}
func (fakeAircraft) Station() (float64, float64, bool) { return -23.43, -46.47, true }

// The emergency watch end to end, on a replayed capture: an opening on
// 121.500 MHz with no output configured reaches the host's alert sink, is
// recorded under the emergency directory and linked to its activity row,
// the row carries the aircraft near the station (lowest first, the far one
// left out), and an IQ snippet is written.
func TestReceiver_EmergencyWatchEndToEnd(t *testing.T) {
	dir := testtmp.Dir(t)
	path := filepath.Join(dir, "airband.json")
	iq := writeGuardIQ(t)
	c := config.Default()
	c.Devices = []config.Device{{ID: "file", Driver: "iqfile", URL: iq, Enabled: true, SampleRate: guardRate, Gain: "auto"}}
	c.Channels = []config.Channel{{ID: "emg", Label: "Guard", FreqHz: 121_500_000, Mode: "am", Enabled: true,
		Squelch: config.Squelch{Mode: "auto"}}}
	c.Watch.IQSnippet = true
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	alerts := make(chan watch.Alert, 64)
	r, err := New(Options{ConfigPath: path, Sources: []device.Source{}, Aircraft: fakeAircraft{},
		Alerts: func(a watch.Alert) {
			select {
			case alerts <- a:
			default:
			}
		},
		Opener: engine.OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
			return iqfile.Open(iqfile.Options{Path: iq, Loop: true, Realtime: true})
		})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })

	deadline := time.After(30 * time.Second)
	var open, closed bool
	for !open || !closed {
		select {
		case a := <-alerts:
			if a.Channel != "emg" || a.Label != "Guard" || a.FreqHz != 121_500_000 {
				t.Fatalf("alert %+v", a)
			}
			open = open || a.Open
			closed = closed || (open && !a.Open)
		case <-deadline:
			t.Fatalf("alerts: open %v, close %v", open, closed)
		}
	}

	// The activity row with its recording and aircraft (the recorder closes the file
	// on the close block, the logger links it: poll the API like the UI does).
	type row struct {
		File     string `json:"file"`
		Aircraft []struct {
			Hex   string `json:"hex"`
			AltFt int    `json:"alt_ft"`
		} `json:"aircraft"`
	}
	var got row
	for got.File == "" {
		select {
		case <-deadline:
			t.Fatalf("no recorded activity row: %+v", got)
		case <-time.After(50 * time.Millisecond):
		}
		w := get(t, r.Handler(), "/api/v1/airband/activity?channel=emg&with_file=1&aircraft=PTABC")
		var page struct {
			Items []row `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Items) > 0 {
			got = page.Items[0]
		}
	}
	rel, err := filepath.Rel(filepath.Join(dir, EmergencyDir), got.File)
	if err != nil || filepath.IsAbs(rel) || rel[:2] == ".." {
		t.Fatalf("recording %s is not under the emergency directory", got.File)
	}
	if len(got.Aircraft) != 2 || got.Aircraft[0].Hex != "E49001" || got.Aircraft[0].AltFt != 800 || got.Aircraft[1].Hex != "E48ABC" {
		t.Fatalf("aircraft %+v", got.Aircraft)
	}

	w := get(t, r.Handler(), "/api/v1/airband/status")
	var st struct {
		Watch struct {
			Emergency, Aircraft bool
		} `json:"watch"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || !st.Watch.Emergency || !st.Watch.Aircraft {
		t.Fatalf("status watch %s (%v)", w.Body.String(), err)
	}

	// The snippet needs 2 s after the opening: poll its list.
	for {
		w := get(t, r.Handler(), "/api/v1/airband/iq-snippets")
		var l struct {
			Items []struct {
				Path    string `json:"path"`
				Channel string `json:"channel"`
			} `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		if len(l.Items) > 0 {
			if l.Items[0].Channel != "emg" {
				t.Fatalf("snippet %+v", l.Items[0])
			}
			if w := get(t, r.Handler(), "/api/v1/airband/iq-snippets/file?path="+l.Items[0].Path); w.Code != 200 || w.Body.Len() == 0 {
				t.Fatalf("snippet download: %d", w.Code)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("no IQ snippet")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

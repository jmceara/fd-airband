package api

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/counters"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/internal/siggen"
	"github.com/jmceara/fd-airband/output"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/iqfile"
	"github.com/jmceara/fd-sdr/eeprom"
)

const (
	iqRate   = 256_000
	iqCentre = 118_100_000
	iqLoopS  = 6 // one 2 s transmission (1 s → 3 s) per loop
)

// writeIQ writes a looping capture: an AM 1 kHz tone 25 kHz above centre
// from 1 s to 3 s of every 6 s, over noise.
func writeIQ(t *testing.T) string {
	t.Helper()
	path := filepath.Join(testtmp.Dir(t), "api.cu8")
	n := iqRate * iqLoopS
	x := make([]complex64, n)
	g := siggen.New(iqRate, 11)
	g.Noise(x, -30)
	g.AM(x[iqRate*1:iqRate*3], 25_000, 1000, 0.6, 0.05, 0, 0)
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

func testChannel(id string, hz int64) config.Channel {
	return config.Channel{ID: id, Label: id, FreqHz: hz, Mode: "am", Enabled: true, Squelch: config.Squelch{Mode: "auto"}}
}

// rig is an API over a real engine, router, live hub and activity store.
type rig struct {
	t      *testing.T
	dir    string
	cfg    *ConfigStore
	eng    *engine.Engine
	router *output.Router
	live   *output.LiveHub
	mixers *output.Mixers
	store  *activity.Store
	h      *Handler
	srv    *httptest.Server
	client *http.Client
}

type rigOpts struct {
	standalone bool
	iq         string // "" = no device
	initial    *config.Config
	devices    *device.Manager // nil = no device manager
	identity   *eeprom.Service
	station    func() (lat, lon float64, ok bool) // the host's station (GET suggest)
	trans      Transcriber                        // speech-to-text queue (nil = none)
	keywords   KeywordFeed                        // keyword alerts for ws/events (nil = none)
	counters   *counters.Counter                  // the Activity counters (nil = none)
	remote     RemoteProber                       // POST devices/remote/test (nil = 503)
	atis       ATISFeed                           // GET atis (nil = empty)
}

func newRig(t *testing.T, o rigOpts) *rig {
	t.Helper()
	r := &rig{t: t, dir: testtmp.Dir(t)}
	var err error
	r.store, err = activity.Open(filepath.Join(r.dir, "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	r.router = output.NewRouter(output.RouterOptions{StopTimeout: 300 * time.Millisecond,
		Factories: map[string]output.Factory{"file": output.FileFactory(output.RecorderOptions{BaseDir: r.dir})}})
	r.live = output.NewLiveHub("adpcm", 256)
	r.mixers = output.NewMixers(output.MixersOptions{Out: output.Tee{r.router, r.live}})
	r.eng, err = engine.New(engine.Options{Audio: output.Tee{r.router, r.live, r.mixers}, Lossless: o.iq != "",
		Opener: engine.OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
			return iqfile.Open(iqfile.Options{Path: o.iq, Loop: true})
		})})
	if err != nil {
		t.Fatal(err)
	}
	apply := func(c *config.Config) error {
		r.router.Apply(c.Outputs)
		r.mixers.Apply(c.Mixers, c.Channels)
		r.live.SetCodec(c.Audio.StreamCodec)
		return r.eng.Apply(c)
	}
	init := o.initial
	if init == nil {
		init = config.Default()
	}
	if o.iq != "" {
		init.Devices = []config.Device{{ID: "file", Driver: "iqfile", URL: o.iq, Enabled: true, SampleRate: iqRate}}
		init.Channels = []config.Channel{testChannel("twr", iqCentre+25_000), testChannel("gnd", iqCentre-40_000)}
	}
	path := filepath.Join(r.dir, "airband.json")
	if err := config.Save(path, init); err != nil {
		t.Fatal(err)
	}
	r.cfg = NewConfigStore(path, init, apply)
	if err := apply(r.cfg.Current()); err != nil {
		t.Fatal(err)
	}
	r.h, err = New(Options{Engine: r.eng, Config: r.cfg, Router: r.router, Live: r.live, Activity: r.store,
		Devices: o.devices, Identity: o.identity, BaseDir: r.dir, Standalone: o.standalone, BcryptCost: bcrypt.MinCost,
		Station: o.station, Transcriber: o.trans, Keywords: o.keywords, Counters: o.counters, Remote: o.remote, ATIS: o.atis})
	if err != nil {
		t.Fatal(err)
	}
	r.srv = httptest.NewServer(r.h)
	r.client = r.srv.Client()
	t.Cleanup(func() {
		r.srv.CloseClientConnections()
		r.h.Close()
		r.srv.Close()
		r.eng.Close()
		r.mixers.Close()
		r.router.Close()
		r.store.Close()
	})
	return r
}

type resp struct {
	code int
	ct   string
	body []byte
	hdr  http.Header
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

// do sends a request; body may be nil, a string (raw JSON) or a value.
func (r *rig) do(method, path string, body any, cookies ...*http.Cookie) resp {
	r.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			r.t.Fatal(err)
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, r.srv.URL+Prefix+path, rd)
	if err != nil {
		r.t.Fatal(err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := r.client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return resp{code: res.StatusCode, ct: res.Header.Get("Content-Type"), body: data, hdr: res.Header}
}

func (r *rig) expect(method, path string, body any, code int) resp {
	r.t.Helper()
	got := r.do(method, path, body)
	if got.code != code {
		r.t.Fatalf("%s %s: status %d, want %d: %s", method, path, got.code, code, got.body)
	}
	if len(got.body) > 0 && code != http.StatusNoContent && !strings.HasPrefix(got.ct, "application/json") &&
		!strings.HasPrefix(got.ct, "audio/") {
		r.t.Fatalf("%s %s: content-type %q", method, path, got.ct)
	}
	return got
}

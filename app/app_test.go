package app

import (
	"context"
	"encoding/json"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
)

// noDevice is an Opener that never has a dongle: the receiver must still serve.
var noDevice = engine.OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
	return nil, driver.ErrNotFound
})

func newTestReceiver(t *testing.T) (*Receiver, string) {
	t.Helper()
	dir := testtmp.Dir(t)
	path := filepath.Join(dir, "airband.json")
	r, err := New(Options{ConfigPath: path, Opener: noDevice, Sources: []device.Source{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, path
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestReceiver_ServesAPIAndUI(t *testing.T) {
	r, path := newTestReceiver(t)

	w := get(t, r.Handler(), "/api/v1/airband/status")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	var st struct {
		Engine struct {
			Devices []any `json:"devices"`
		} `json:"engine"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Engine.Devices) != 0 {
		t.Fatalf("a receiver without configured devices must open none: %v", st.Engine.Devices)
	}

	w = get(t, r.Handler(), "/")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("UI: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("the default airband.json must have been written: %v", err)
	}
}

func TestReceiver_NoLoginWhenEmbedded(t *testing.T) {
	r, _ := newTestReceiver(t)
	// Default() asks for the standalone login; embedded in the host the API
	// must answer without a session (the host authenticates before it).
	if w := get(t, r.Handler(), "/api/v1/airband/config"); w.Code != http.StatusOK {
		t.Fatalf("config: %d %s", w.Code, w.Body.String())
	}
}

func TestReceiver_HotReloadsTheFile(t *testing.T) {
	r, path := newTestReceiver(t)
	<-r.watching
	c := config.Default()
	c.Channels = []config.Channel{{ID: "twr", Label: "Tower", FreqHz: 118_050_000, Mode: "am", Enabled: true, Squelch: config.Squelch{Mode: "auto"}}}
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(r.Config().Channels) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("airband.json edited on disk was not applied")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := r.Config().Channels[0].ID; got != "twr" {
		t.Fatalf("channel %q", got)
	}
}

func TestReceiver_CloseIsIdempotentAndSetExternalSafe(t *testing.T) {
	r, _ := newTestReceiver(t)
	r.SetExternal([]device.ExternalClaim{{Index: 0, Owner: device.OwnerDump1090}})
	r.SetExternal(nil)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(get(t, r.Handler(), "/").Body); err != nil {
		t.Fatal(err)
	}
}

func TestNew_RejectsAMissingConfigPath(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("New without ConfigPath must fail")
	}
}

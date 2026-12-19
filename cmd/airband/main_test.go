package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/app"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/version"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/driver"
)

const wait = 20 * time.Second

// fakeDrivers makes the receiver independent of the machine: no native library
// is probed and no dongle can be opened.
func fakeDrivers(o *app.Options) {
	o.Sources = []device.Source{}
	o.Opener = engine.OpenerFunc(func(context.Context, config.Device) (driver.Device, error) {
		return nil, driver.ErrNotFound
	})
}

// started is a run() in a goroutine, bound to a kernel-chosen loopback port.
type started struct {
	addr   string
	cancel context.CancelFunc
	done   chan error // receives run's result once
	result error
	ended  bool
}

func start(t *testing.T, args ...string) *started {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &started{cancel: cancel, done: make(chan error, 1)}
	listening := make(chan net.Addr, 1)
	go func() {
		s.done <- run(ctx, args, io.Discard, io.Discard, hooks{
			OnListen: func(a net.Addr) { listening <- a },
			Adjust:   fakeDrivers,
		})
	}()
	select {
	case a := <-listening:
		s.addr = a.String()
	case err := <-s.done:
		cancel()
		t.Fatalf("run ended before listening: %v", err)
	case <-time.After(wait):
		cancel()
		t.Fatal("run did not start listening")
	}
	t.Cleanup(func() { s.stop(t) })
	return s
}

func (s *started) stop(t *testing.T) error {
	t.Helper()
	s.cancel()
	if s.ended {
		return s.result
	}
	select {
	case s.result = <-s.done:
		s.ended = true
		return s.result
	case <-time.After(wait):
		t.Error("run did not return after the context ended")
		return errors.New("run did not return")
	}
}

func fetch(t *testing.T, url string) (int, string, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
}

func TestRun_ServesAPIAndUIThenShutsDownCleanly(t *testing.T) {
	dir := testtmp.Dir(t)
	cfg := filepath.Join(dir, "etc", "airband.json")
	data := filepath.Join(dir, "var")
	s := start(t, "-config", cfg, "-data", data, "-listen", "127.0.0.1:0")
	base := "http://" + s.addr

	code, ct, body := fetch(t, base+"/api/v1/airband/auth")
	if code != http.StatusOK || !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("auth status: %d %q %s", code, ct, body)
	}
	code, ct, _ = fetch(t, base+"/")
	if code != http.StatusOK || !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("UI: %d %q", code, ct)
	}
	// Standalone: the built-in login protects the API (the host embeds it with the login off).
	if code, _, body = fetch(t, base+"/api/v1/airband/status"); code != http.StatusUnauthorized {
		t.Fatalf("status without a session: %d %s", code, body)
	}

	if err := s.stop(t); err != nil {
		t.Fatalf("clean shutdown returned %v", err)
	}
	if _, err := http.Get(base + "/api/v1/airband/auth"); err == nil {
		t.Fatal("the port is still serving after shutdown")
	}
	if _, err := config.Load(cfg); err != nil {
		t.Fatalf("the default airband.json must have been written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "activity.db")); err != nil {
		t.Fatalf("activity.db belongs in -data: %v", err)
	}
}

func TestRun_ListenComesFromTheConfigFileWhenNoFlag(t *testing.T) {
	cfg := filepath.Join(testtmp.Dir(t), "airband.json")
	c := config.Default()
	c.Web.Listen = "127.0.0.1:0"
	if err := config.Save(cfg, c); err != nil {
		t.Fatal(err)
	}
	s := start(t, "-config", cfg)
	if !strings.HasPrefix(s.addr, "127.0.0.1:") {
		t.Fatalf("listening on %q, want the configured loopback address", s.addr)
	}
	if code, _, _ := fetch(t, "http://"+s.addr+"/"); code != http.StatusOK {
		t.Fatalf("UI: %d", code)
	}
}

func TestRun_ConfigAndDataFromTheEnvironment(t *testing.T) {
	dir := testtmp.Dir(t)
	t.Setenv(envConfig, filepath.Join(dir, "env.json"))
	t.Setenv(envData, filepath.Join(dir, "envdata"))
	s := start(t, "-listen", "127.0.0.1:0")
	if err := s.stop(t); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "env.json"), filepath.Join(dir, "envdata", "activity.db")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("the environment was not honoured: %v", err)
		}
	}
}

func TestRun_FlagsOverrideTheEnvironment(t *testing.T) {
	dir := testtmp.Dir(t)
	t.Setenv(envConfig, filepath.Join(dir, "env.json"))
	s := start(t, "-config", filepath.Join(dir, "flag.json"), "-listen", "127.0.0.1:0")
	if err := s.stop(t); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "env.json")); err == nil {
		t.Fatal("-config must win over " + envConfig)
	}
	if _, err := os.Stat(filepath.Join(dir, "flag.json")); err != nil {
		t.Fatal(err)
	}
}

func TestRun_Version(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-version"}, &out, io.Discard, hooks{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "FD Airband "+version.String()) {
		t.Fatalf("version output %q", out.String())
	}
}

func TestRun_CommandLineMistakesAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"-nope"}, {"extra"}} {
		var usage bytes.Buffer
		err := run(context.Background(), args, io.Discard, &usage, hooks{})
		if !errors.As(err, new(usageError)) {
			t.Fatalf("%v: got %v, want a usage error", args, err)
		}
		if usage.Len() == 0 {
			t.Fatalf("%v: nothing explains the mistake", args)
		}
	}
	if err := run(context.Background(), []string{"-h"}, io.Discard, io.Discard, hooks{}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("-h: %v", err)
	}
}

func TestRun_AnUnreadableConfigStopsTheStart(t *testing.T) {
	cfg := filepath.Join(testtmp.Dir(t), "airband.json")
	if err := os.WriteFile(cfg, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"-config", cfg, "-listen", "127.0.0.1:0"}, io.Discard, io.Discard, hooks{OnListen: func(net.Addr) {
		t.Error("must not listen with a broken configuration")
	}, Adjust: fakeDrivers})
	if err == nil {
		t.Fatal("a broken airband.json must stop the start, not be replaced by the defaults")
	}
	if b, _ := os.ReadFile(cfg); string(b) != "{ not json" {
		t.Fatal("the operator's file was overwritten")
	}
}

func TestRun_AddressInUseIsReported(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	cfg := filepath.Join(testtmp.Dir(t), "airband.json")
	err = run(context.Background(), []string{"-config", cfg, "-listen", busy.Addr().String()}, io.Discard, io.Discard, hooks{Adjust: fakeDrivers})
	if err == nil || !strings.Contains(err.Error(), busy.Addr().String()) {
		t.Fatalf("want an error naming the address, got %v", err)
	}
}

func TestRecoverPanics_RegressionKeepsTheReceiverUp(t *testing.T) {
	var logged string
	h := recoverPanics(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			panic("boom")
		}
		_, _ = w.Write([]byte("fine"))
	}), func(f string, a ...any) { logged = f })

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if w.Code != http.StatusInternalServerError || logged == "" {
		t.Fatalf("panic: code %d, logged %q", w.Code, logged)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if w.Code != http.StatusOK || w.Body.String() != "fine" {
		t.Fatalf("after a panic: %d %q", w.Code, w.Body.String())
	}
}

func TestRecoverPanics_PassesAbortHandlerThrough(t *testing.T) {
	h := recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }), func(string, ...any) {})
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Fatal("http.ErrAbortHandler must reach net/http untouched")
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestStartCPUProfileWritesAProfile(t *testing.T) {
	path := filepath.Join(testtmp.Dir(t), "cpu.pprof")
	stop, err := startCPUProfile(path)
	if err != nil {
		t.Skipf("another profile is running: %v", err)
	}
	stop()
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		t.Fatalf("profile not written: %v", err)
	}
	if _, err := startCPUProfile(filepath.Join(path, "x")); err == nil {
		t.Fatal("a path that cannot be created must fail")
	}
}

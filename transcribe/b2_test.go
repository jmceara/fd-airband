package transcribe

import (
	"context"
	"errors"
	"fmt"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
)

// The remote client retries what failed for the server's sake (5xx, 429, connection refused) with a growing wait,
// never a rejected clip (4xx), and gives up when the context ends.
func TestRemoteRetries(t *testing.T) {
	wav := writeWAV(t, testtmp.Dir(t), "a.wav", 1000)
	var calls atomic.Int32
	fail := int32(2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= fail {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, verboseAnswer)
	}))
	defer srv.Close()
	r := &Remote{URL: srv.URL, RetryDelay: time.Millisecond}
	if res, err := r.Transcribe(context.Background(), Clip{Path: wav}); err != nil || res.Text == "" || calls.Load() != 3 {
		t.Fatalf("two failures then success: calls %d, %v", calls.Load(), err)
	}
	calls.Store(0)
	fail = 10
	if _, err := r.Transcribe(context.Background(), Clip{Path: wav}); !errors.Is(err, ErrUnavailable) || calls.Load() != 3 {
		t.Errorf("gave up after %d calls: %v", calls.Load(), err)
	}
	calls.Store(0)
	if _, err := (&Remote{URL: srv.URL, Retries: -1}).Transcribe(context.Background(), Clip{Path: wav}); err == nil || calls.Load() != 1 {
		t.Errorf("retries -1: %d calls", calls.Load())
	}

	var bad atomic.Int32
	rej := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		bad.Add(1)
		http.Error(w, "bad file", http.StatusBadRequest)
	}))
	defer rej.Close()
	if _, err := (&Remote{URL: rej.URL, RetryDelay: time.Millisecond}).Transcribe(context.Background(), Clip{Path: wav}); !errors.Is(err, ErrClip) || bad.Load() != 1 {
		t.Errorf("4xx retried: %d calls, %v", bad.Load(), err)
	}

	// a server that is gone: refused connections are retried, then unavailable
	gone := httptest.NewServer(http.NotFoundHandler())
	u := gone.URL
	gone.Close()
	if _, err := (&Remote{URL: u, RetryDelay: time.Millisecond}).Transcribe(context.Background(), Clip{Path: wav}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("gone: %v", err)
	}
	// the context ends during the wait: the server cancels it on the first (failed) answer
	ctx, cancel := context.WithCancel(context.Background())
	var once atomic.Int32
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		once.Add(1)
		http.Error(w, "busy", http.StatusServiceUnavailable)
		cancel()
	}))
	defer busy.Close()
	if _, err := (&Remote{URL: busy.URL, RetryDelay: time.Hour}).Transcribe(ctx, Clip{Path: wav}); !errors.Is(err, ErrUnavailable) || once.Load() != 1 {
		t.Errorf("cancelled during the wait: %d calls, %v", once.Load(), err)
	}
}

// mode auto: local where the board suggests it and whisper-server and the model are installed; else remote when an
// address is configured; else local, reported unavailable with what is missing.
func TestServiceAutoMode(t *testing.T) {
	r := newRig(t)
	var built []string
	r.svc.o.NewEngine = func(tr config.Transcription, _ Found, _ int) Engine { built = append(built, tr.Mode); return r.eng }
	cases := []struct {
		found     Found
		url, want string
		state     string
	}{
		{Found{Binary: "b", Model: "m", Name: "tiny", Suggest: "local"}, "http://srv:8080", "local", StateIdle},
		{Found{Binary: "b", Model: "m", Name: "tiny", Suggest: "remote"}, "http://srv:8080", "remote", StateIdle},
		{Found{Name: "tiny", Suggest: "local"}, "http://srv:8080", "remote", StateIdle},
		{Found{Name: "tiny", Suggest: "local"}, "", "local", StateUnavailable},
	}
	for i, c := range cases {
		found := c.found
		r.svc.o.Detect = func(string, string, string) Found { return found }
		r.cfg.Transcription = config.Transcription{Mode: "auto", Model: "auto", URL: c.url, Threads: i + 1} // Threads forces a rebuild
		r.svc.Apply(r.cfg)
		st := r.svc.Status()
		if st.Mode != "auto" || st.Engine != c.want || st.State != c.state || built[len(built)-1] != c.want {
			t.Errorf("case %d: status %+v, built %v", i, st, built)
		}
	}
	// auto transcribes like the explicit modes
	writeWAV(t, r.dir, "a.wav", 1000)
	r.svc.Linked(r.row(t, "twr", "a.wav", 1000))
	if r.svc.Status().Queue != 1 {
		t.Error("auto did not queue")
	}
	if _, err := r.svc.Request(context.Background(), r.row(t, "twr", "a.wav", 1000).ID); err != nil {
		t.Errorf("auto request: %v", err)
	}
}

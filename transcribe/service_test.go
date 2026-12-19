package transcribe

import (
	"context"
	"errors"
	"github.com/jmceara/fd-airband/internal/testtmp"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/config"
)

// fakeEngine answers from a script: err for the next calls, else "text of <channel>".
type fakeEngine struct {
	mu      sync.Mutex
	errs    []error
	clips   []Clip
	closed  bool
	threads int
	text    string // when set, the text every clip answers
}

func (f *fakeEngine) Transcribe(_ context.Context, c Clip) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clips = append(f.clips, c)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		if err != nil {
			return Result{}, err
		}
	}
	txt := "text of " + c.Channel
	if f.text != "" {
		txt = f.text
	}
	return Result{Text: txt, Confidence: 0.8, Language: "en", ProcMs: 500, AudioMs: 2000,
		Engine: "local", Model: "tiny"}, nil
}

func (f *fakeEngine) Close() error { f.closed = true; return nil }

type rig struct {
	svc   *Service
	store *activity.Store
	eng   *fakeEngine
	cfg   *config.Config
	now   time.Time
	drops uint64
	dir   string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{dir: testtmp.Dir(t), now: t0, eng: &fakeEngine{}}
	var err error
	r.store, err = activity.Open(filepath.Join(r.dir, "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.store.Close() })
	r.cfg = config.Default()
	r.cfg.Channels = []config.Channel{{ID: "twr", Label: "SBGR TWR", FreqHz: 132_750_000}, {ID: "gnd", Label: "GND", FreqHz: 121_700_000}}
	r.cfg.Transcription = config.Transcription{Mode: "local", Model: "tiny", Language: "en"}
	budget := &Budget{Cores: 4, Hold: time.Minute, Drops: func() (uint64, float64) { return r.drops, 0.5 }}
	r.svc = NewService(ServiceOptions{Store: r.store, Config: func() *config.Config { return r.cfg }, Budget: budget,
		DataDir: r.dir, Now: func() time.Time { return r.now },
		Detect: func(string, string, string) Found {
			return Found{Binary: "whisper-server", Model: "m.bin", Name: "tiny", Board: "test", Suggest: "local"}
		},
		NewEngine: func(_ config.Transcription, _ Found, threads int) Engine { r.eng.threads = threads; return r.eng }})
	r.svc.Apply(r.cfg)
	return r
}

// row inserts a transmission with a WAV recording (or the given file name) and returns it.
func (r *rig) row(t *testing.T, ch, file string, ms int64, calls ...string) activity.Entry {
	t.Helper()
	e := activity.Entry{Start: r.now, DurationMs: ms, Channel: ch, File: file}
	for _, c := range calls {
		e.Aircraft = append(e.Aircraft, activity.Aircraft{Hex: "e48000", Callsign: c})
	}
	if err := r.store.Insert(context.Background(), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// The automatic path: a recording of a transcribed channel is queued and transcribed with the channel's prompt (its
// label, the aircraft nearby), the text lands on the row; other channels, non-WAV and very short clips are skipped.
func TestServiceTranscribesLinkedRecordings(t *testing.T) {
	r := newRig(t)
	r.cfg.Transcription.Channels = []string{"twr"}
	r.svc.Apply(r.cfg)
	ctx := context.Background()
	wav := writeWAV(t, r.dir, "twr.wav", 1500)
	e := r.row(t, "twr", "twr.wav", 1500, "TAM3054")
	r.svc.Linked(e)
	r.svc.Linked(r.row(t, "gnd", "gnd.wav", 1500))  // channel not chosen
	r.svc.Linked(r.row(t, "twr", "x.ogg", 1500))    // Opus recording
	r.svc.Linked(r.row(t, "twr", "short.wav", 200)) // too short
	if st := r.svc.Status(); st.Queue != 1 || st.Skipped != 2 || st.Threads != 2 || st.State != StateIdle {
		t.Fatalf("status %+v", st)
	}
	if did, _ := r.svc.Step(ctx); !did {
		t.Fatal("nothing done")
	}
	if len(r.eng.clips) != 1 {
		t.Fatalf("clips %+v", r.eng.clips)
	}
	c := r.eng.clips[0]
	if c.Path != wav || c.Language != "en" || !strings.Contains(c.Prompt, "SBGR TWR") || !strings.Contains(c.Prompt, "TAM3054") {
		t.Errorf("clip %+v", c)
	}
	got, err := r.store.Get(ctx, e.ID)
	if err != nil || got.Transcript == nil || got.Transcript.Text != "text of twr" || got.Transcript.Engine != "local" ||
		got.Transcript.Confidence != 0.8 || !got.Transcript.At.Equal(t0) {
		t.Fatalf("stored %+v %v", got.Transcript, err)
	}
	if st := r.svc.Status(); st.Done != 1 || st.RTF != 0.25 || st.Queue != 0 {
		t.Errorf("status after %+v", st)
	}
	page, err := r.store.List(ctx, activity.Query{Text: "OF TW"})
	if err != nil || page.Total != 1 || page.Items[0].ID != e.ID {
		t.Errorf("search: %+v %v", page, err)
	}
}

// Reception first: after a dropped block nothing is transcribed until the pause has passed; an unavailable engine
// puts the clip back at the head; a clip that waited longer than max_age_h is dropped.
func TestServiceBudgetAndUnavailableEngine(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	writeWAV(t, r.dir, "a.wav", 1000)
	r.svc.Step(ctx) // empty queue: idle
	r.svc.Linked(r.row(t, "twr", "a.wav", 1000))
	r.svc.o.Budget.Check(r.now) // primes the drop counter
	r.drops++
	if did, _ := r.svc.Step(ctx); did {
		t.Fatal("worked while reception dropped blocks")
	}
	if st := r.svc.Status(); st.State != StatePaused || st.Reason != ReasonDrops || st.Queue != 1 {
		t.Fatalf("paused status %+v", st)
	}
	r.now = r.now.Add(2 * time.Minute)
	r.eng.errs = []error{ErrUnavailable}
	if did, unavailable := r.svc.Step(ctx); !did || !unavailable {
		t.Fatalf("unavailable: %v %v", did, unavailable)
	}
	if st := r.svc.Status(); st.State != StateUnavailable || st.Queue != 1 || st.LastError == "" {
		t.Fatalf("unavailable status %+v", st)
	}
	if did, _ := r.svc.Step(ctx); !did || r.svc.Status().Done != 1 {
		t.Fatalf("retry: %+v", r.svc.Status())
	}
	// a rejected clip is counted and dropped
	r.svc.Linked(r.row(t, "twr", "a.wav", 1000))
	r.eng.errs = []error{ErrClip}
	r.svc.Step(ctx)
	if st := r.svc.Status(); st.Failed != 1 || st.Queue != 0 {
		t.Errorf("rejected clip: %+v", st)
	}
	// too old
	r.svc.Linked(r.row(t, "twr", "a.wav", 1000))
	r.now = r.now.Add(7 * time.Hour)
	r.svc.Step(ctx)
	if st := r.svc.Status(); st.DroppedAge != 1 || st.Done != 1 {
		t.Errorf("aged: %+v", st)
	}
}

// Manual requests (POST transcribe/{id}): any channel, the errors the API maps; mode off stops the engine.
func TestServiceRequestAndModes(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	writeWAV(t, r.dir, "g.wav", 1000)
	e := r.row(t, "gnd", "g.wav", 1000)
	if pos, err := r.svc.Request(ctx, e.ID); err != nil || pos != 1 {
		t.Fatalf("request: %d %v", pos, err)
	}
	if _, err := r.svc.Request(ctx, 9999); !errors.Is(err, activity.ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := r.svc.Request(ctx, r.row(t, "twr", "", 1000).ID); !errors.Is(err, ErrNoFile) {
		t.Errorf("no file: %v", err)
	}
	if _, err := r.svc.Request(ctx, r.row(t, "twr", "x.ogg", 1000).ID); !errors.Is(err, ErrClip) {
		t.Errorf("ogg: %v", err)
	}
	r.svc.Step(ctx)
	if got, _ := r.store.Get(ctx, e.ID); got.Transcript == nil {
		t.Fatal("manual request not transcribed")
	}
	r.cfg.Transcription.Mode = "off"
	r.svc.Apply(r.cfg)
	if !r.eng.closed || r.svc.Status().State != StateOff {
		t.Errorf("off: closed %v status %+v", r.eng.closed, r.svc.Status())
	}
	if _, err := r.svc.Request(ctx, e.ID); !errors.Is(err, ErrOff) {
		t.Errorf("request while off: %v", err)
	}
	r.svc.Linked(e)
	if r.svc.Status().Queue != 0 {
		t.Error("queued while off")
	}
	// local without binary or model: unavailable with the reason, until the configuration changes
	r.svc.o.Detect = func(string, string, string) Found { return Found{Name: "base"} }
	r.cfg.Transcription.Mode = "local"
	r.svc.Apply(r.cfg)
	if st := r.svc.Status(); st.State != StateUnavailable || !strings.Contains(st.Reason, "whisper-server") || st.Binary {
		t.Errorf("missing binary: %+v", st)
	}
	r.svc.Step(ctx)
	if st := r.svc.Status(); st.State != StateUnavailable {
		t.Errorf("idle step cleared the reason: %+v", st)
	}
}

// Run picks queued clips up by itself and stops with its context.
func TestServiceRun(t *testing.T) {
	r := newRig(t)
	r.svc.o.Now = time.Now
	writeWAV(t, r.dir, "a.wav", 1000)
	e := r.row(t, "twr", "a.wav", 1000)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { r.svc.Run(ctx); close(done) }()
	r.svc.Linked(e)
	for ctx.Err() == nil {
		if got, _ := r.store.Get(context.Background(), e.ID); got.Transcript != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	if ctx.Err() != nil {
		t.Fatal("Run never transcribed the clip")
	}
	cancel()
	<-done
}

// OnTranscript is told about every stored transcript, with the row and the text; a panicking hook does not stop the worker.
func TestServiceOnTranscriptHook(t *testing.T) {
	r := newRig(t)
	var got []string
	r.svc.o.OnTranscript = func(e activity.Entry, tr activity.Transcript) {
		got = append(got, e.Channel+":"+tr.Text)
		panic("hook")
	}
	writeWAV(t, r.dir, "twr.wav", 1500)
	r.svc.Linked(r.row(t, "twr", "twr.wav", 1500))
	if did, _ := r.svc.Step(context.Background()); !did {
		t.Fatal("nothing done")
	}
	if len(got) != 1 || got[0] != "twr:text of twr" {
		t.Errorf("hook calls %v", got)
	}
	if st := r.svc.Status(); st.Done != 1 {
		t.Errorf("status %+v", st)
	}
}

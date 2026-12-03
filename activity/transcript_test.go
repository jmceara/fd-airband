package activity

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// Transcripts: stored once per row (replaced when transcribed again), attached by Get and List, searched by
// ?q (case-insensitive, LIKE wildcards taken literally), pruned with their row.
func TestStore_Transcripts(t *testing.T) {
	s := openStore(t)
	seed(t, s)
	ctx := context.Background()
	tr := Transcript{Text: "Guarulhos tower, TAM3054 cleared to land 100%", Confidence: 0.82, Language: "en", ProcMs: 900,
		Engine: "local", Model: "tiny", At: base}
	if err := s.SetTranscript(ctx, 3, tr); err != nil {
		t.Fatal(err)
	}
	tr.Text = "Guarulhos tower, TAM3054 cleared to land runway 28"
	if err := s.SetTranscript(ctx, 3, tr); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTranscript(ctx, 9999, tr); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown row: %v", err)
	}
	e, err := s.Get(ctx, 3)
	if err != nil || e.Transcript == nil || e.Transcript.Text != tr.Text || e.Transcript.Confidence != 0.82 || !e.Transcript.At.Equal(base) {
		t.Fatalf("get %+v %v", e.Transcript, err)
	}
	if e, _ := s.Get(ctx, 4); e.Transcript != nil {
		t.Error("transcript on another row")
	}
	for q, want := range map[string]int{"tam3054": 1, "RUNWAY 28": 1, "100%": 0, "_": 0, "mayday": 0} {
		p, err := s.List(ctx, Query{Text: q})
		if err != nil || p.Total != want {
			t.Errorf("q=%q: total %d (%v)", q, p.Total, err)
		}
		if want == 1 && (len(p.Items) != 1 || p.Items[0].Transcript == nil) {
			t.Errorf("q=%q: items %+v", q, p.Items)
		}
	}
	if _, err := s.Prune(ctx, base.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM activity_text`).Scan(&n); err != nil || n != 0 {
		t.Errorf("transcripts left after prune: %d %v", n, err)
	}
}

// The logger tells the transcription hook every row that got its recording, in both link orders, with the duration.
func TestLogger_LinkedHook(t *testing.T) {
	s := openStore(t)
	var mu sync.Mutex
	var got []Entry
	l := NewLogger(s, LoggerOptions{MaxAge: -1, Linked: func(e Entry) { mu.Lock(); got = append(got, e); mu.Unlock() }})
	ev := make(chan engine.Event, 16)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx, ev); close(done) }()
	a, b := base, base.Add(time.Minute)
	ev <- sq("twr", a, true, 0)
	l.FileWritten("twr", a, "a.wav") // while open: linked at the insert
	ev <- sq("twr", a.Add(2*time.Second), false, 2*time.Second)
	ev <- sq("app", b, true, 0)
	ev <- sq("app", b.Add(3*time.Second), false, 3*time.Second)
	ev <- sq("gnd", base.Add(2*time.Minute), true, 0)
	ev <- sq("gnd", base.Add(2*time.Minute+time.Second), false, time.Second) // never gets a file
	waitRows(t, s, 3)
	l.FileWritten("app", b, "b.wav") // after the insert: linked by SetFile
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 2 || time.Now().After(deadline) {
			break
		}
		<-time.After(10 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0].Channel != "twr" || got[0].File != "a.wav" || got[0].DurationMs != 2000 ||
		got[1].Channel != "app" || got[1].File != "b.wav" || got[1].DurationMs != 3000 || got[1].ID == 0 {
		t.Fatalf("linked %+v", got)
	}
}

// has_text keeps only the rows with a non-empty transcript, alone or together with the text search.
func TestStore_HasTextFilter(t *testing.T) {
	s := openStore(t)
	seed(t, s)
	ctx := context.Background()
	all, err := s.List(ctx, Query{})
	if err != nil || all.Total < 4 {
		t.Fatalf("seed: %d %v", all.Total, err)
	}
	for id, text := range map[int64]string{2: "cleared to land", 3: ""} {
		if err := s.SetTranscript(ctx, id, Transcript{Text: text, At: base}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.List(ctx, Query{HasText: true})
	if err != nil || p.Total != 1 || p.Items[0].ID != 2 {
		t.Fatalf("has text: %d %+v %v", p.Total, p.Items, err)
	}
	if p, _ = s.List(ctx, Query{HasText: true, Text: "mayday"}); p.Total != 0 {
		t.Errorf("has text + q: %d", p.Total)
	}
	if p, _ = s.List(ctx, Query{HasText: true, Text: "LAND"}); p.Total != 1 {
		t.Errorf("has text + q: %d", p.Total)
	}
}

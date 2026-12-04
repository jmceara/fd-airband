package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/transcribe"
)

type fakeTranscriber struct {
	err error
	ids []int64
}

func (f *fakeTranscriber) Request(_ context.Context, id int64) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.ids = append(f.ids, id)
	return len(f.ids), nil
}

func (f *fakeTranscriber) Status() transcribe.Status {
	return transcribe.Status{Mode: "local", State: transcribe.StateIdle, Queue: len(f.ids), Done: 4, RTF: 0.4}
}

// POST transcribe/{id} queues a transmission (202 with the position) and maps the queue's errors; GET status carries
// the transcription block; GET activity?q= searches the transcripts and returns them with the rows.
func TestHTTP_Transcribe(t *testing.T) {
	ft := &fakeTranscriber{}
	r := newRig(t, rigOpts{trans: ft})
	var body struct {
		Queued   bool `json:"queued"`
		Position int  `json:"position"`
	}
	r.expect("POST", "transcribe/7", nil, http.StatusAccepted).json(t, &body)
	if !body.Queued || body.Position != 1 || len(ft.ids) != 1 || ft.ids[0] != 7 {
		t.Fatalf("%+v %v", body, ft.ids)
	}
	r.expect("POST", "transcribe/abc", nil, http.StatusBadRequest)
	for err, code := range map[error]int{transcribe.ErrOff: 409, activity.ErrNotFound: 404, transcribe.ErrNoFile: 409,
		fmt.Errorf("%w: ogg", transcribe.ErrClip): 422} {
		ft.err = err
		r.expect("POST", "transcribe/7", nil, code)
	}
	var st struct {
		Transcription *transcribe.Status `json:"transcription"`
	}
	r.expect("GET", "status", nil, 200).json(t, &st)
	if st.Transcription == nil || st.Transcription.Mode != "local" || st.Transcription.Done != 4 {
		t.Errorf("status %+v", st.Transcription)
	}

	ctx := context.Background()
	e := activity.Entry{Start: time.Now().Add(-time.Minute), DurationMs: 2000, Channel: "twr", File: "x.wav"}
	if err := r.store.Insert(ctx, &e); err != nil {
		t.Fatal(err)
	}
	other := activity.Entry{Start: time.Now().Add(-2 * time.Minute), DurationMs: 2000, Channel: "twr"}
	if err := r.store.Insert(ctx, &other); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetTranscript(ctx, e.ID, activity.Transcript{Text: "MAYDAY MAYDAY", Confidence: 0.9, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var page activity.Page
	r.expect("GET", "activity?q=mayday", nil, 200).json(t, &page)
	if page.Total != 1 || page.Items[0].ID != e.ID || page.Items[0].Transcript == nil || page.Items[0].Transcript.Text != "MAYDAY MAYDAY" {
		t.Fatalf("search %+v", page)
	}
	long := make([]byte, 101)
	for i := range long {
		long[i] = 'a'
	}
	r.expect("GET", "activity?q="+string(long), nil, http.StatusBadRequest)
}

func TestHTTP_TranscribeWithoutEngine(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.expect("POST", "transcribe/1", nil, http.StatusServiceUnavailable)
	var st map[string]any
	r.expect("GET", "status", nil, 200).json(t, &st)
	if _, has := st["transcription"]; has {
		t.Error("transcription block without an engine")
	}
}

// GET activity?has_text=1 keeps the transcribed rows (and rejects a bad value); it combines with q.
func TestHTTP_ActivityHasText(t *testing.T) {
	r := newRig(t, rigOpts{})
	ctx := context.Background()
	var ids []int64
	for i := 0; i < 3; i++ {
		e := activity.Entry{Start: time.Now().Add(-time.Duration(i+1) * time.Minute), DurationMs: 2000, Channel: "twr"}
		if err := r.store.Insert(ctx, &e); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	for i, text := range []string{"cleared to land", "", "hold short"} {
		if err := r.store.SetTranscript(ctx, ids[i], activity.Transcript{Text: text, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	var page activity.Page
	r.expect("GET", "activity?has_text=1", nil, 200).json(t, &page)
	if page.Total != 2 {
		t.Fatalf("has_text: %+v", page)
	}
	r.expect("GET", "activity?has_text=1&q=hold", nil, 200).json(t, &page)
	if page.Total != 1 || page.Items[0].ID != ids[2] {
		t.Fatalf("has_text+q: %+v", page)
	}
	r.expect("GET", "activity?has_text=0", nil, 200).json(t, &page)
	if page.Total != 3 {
		t.Errorf("has_text=0: %d", page.Total)
	}
	r.expect("GET", "activity?has_text=maybe", nil, http.StatusBadRequest)
}

func TestHTTP_TranscriptionPresets(t *testing.T) {
	r := newRig(t, rigOpts{})
	var body struct {
		Presets []transcribe.Preset `json:"presets"`
	}
	r.expect("GET", "transcription/presets", nil, http.StatusOK).json(t, &body)
	if len(body.Presets) < 6 || body.Presets[0].Language != "pt" || len(body.Presets[0].Vocabulary) != 4 || len(body.Presets[0].Keywords) == 0 {
		t.Fatalf("%+v", body.Presets)
	}
}

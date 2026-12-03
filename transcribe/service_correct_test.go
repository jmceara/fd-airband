package transcribe

import (
	"context"
	"testing"
)

// The transcript is corrected against the aircraft stored with the row, unless the operator turned it off.
func TestServiceCorrectsTranscript(t *testing.T) {
	for _, tc := range []struct {
		name string
		off  bool
		want string
	}{
		{"on", false, "TAM 4695 reporte"},
		{"off", true, "TAM quatro um nove cinco reporte"},
	} {
		r := newRig(t)
		if tc.off {
			f := false
			r.cfg.Transcription.Correct = &f
		}
		r.svc.Apply(r.cfg)
		r.eng.text = "TAM quatro um nove cinco reporte"
		writeWAV(t, r.dir, "twr.wav", 1500)
		e := r.row(t, "twr", "twr.wav", 1500, "TAM4695")
		r.svc.Linked(e)
		if did, _ := r.svc.Step(context.Background()); !did {
			t.Fatalf("%s: nothing done", tc.name)
		}
		got, err := r.store.Get(context.Background(), e.ID)
		if err != nil || got.Transcript == nil || got.Transcript.Text != tc.want {
			t.Errorf("%s: stored %+v %v, want %q", tc.name, got.Transcript, err, tc.want)
		}
	}
}

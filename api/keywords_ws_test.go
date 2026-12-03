package api

import (
	"encoding/json"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/watch"
)

// A transcript with an alert word reaches ws/events as a "kw" frame carrying the row, the channel, the words and the text.
func TestWS_KeywordAlertFrame(t *testing.T) {
	cfg := config.Default()
	cfg.Transcription.Keywords = []string{"TAM3054"}
	kw := watch.NewKeywords(func() *config.Config { return cfg }, func(id string) string { return "Tower" }, nil, nil)
	r := newRig(t, rigOpts{keywords: kw})
	ev := r.dial("ws/events")
	_ = ev.SetReadDeadline(time.Now().Add(20 * time.Second))
	var plan struct{ T string }
	if err := ev.ReadJSON(&plan); err != nil || plan.T != "plan" {
		t.Fatalf("first frame %+v %v", plan, err)
	}
	// The subscription is made before the plan is sent, so an alert raised now is not lost.
	start := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	kw.Observe(activity.Entry{ID: 42, Channel: "twr", Start: start},
		activity.Transcript{Text: "Mayday, TAM 3054 engine failure", Confidence: 0.8123, At: time.Now()})
	var f struct {
		T     string   `json:"t"`
		Ch    string   `json:"ch"`
		ID    int64    `json:"id"`
		TS    int64    `json:"ts"`
		Label string   `json:"label"`
		Words []string `json:"words"`
		Text  string   `json:"text"`
		Conf  float64  `json:"conf"`
	}
	for f.T != "kw" {
		_, msg, err := ev.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(msg, &f); err != nil {
			t.Fatal(err)
		}
	}
	if f.Ch != "twr" || f.ID != 42 || f.TS != start.UnixMilli() || f.Label != "Tower" || len(f.Words) != 2 || f.Words[0] != "mayday" ||
		f.Text != "Mayday, TAM 3054 engine failure" || f.Conf != 0.81 {
		t.Errorf("frame %+v", f)
	}
}

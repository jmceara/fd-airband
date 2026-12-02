package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// A diversity switch reaches the UI as a "div" frame naming the dongle heard.
func TestEventToFrame_Diversity(t *testing.T) {
	at := time.UnixMilli(1_764_000_000_000)
	f, ok := eventToFrame(engine.Event{Kind: engine.EventBranch, Channel: "twr", Device: "rtl1", Time: at,
		LevelDB: -38.04, SNRDB: 21.26})
	if !ok || f.T != "div" || f.Ch != "twr" || f.Dev != "rtl1" || *f.SNR != 21.3 || *f.Lvl != -38 || f.TS != at.UnixMilli() {
		t.Fatalf("frame %+v", f)
	}
}

// The channel's diversity switch is written only when on.
func TestChannelDiversityJSON(t *testing.T) {
	c := config.Channel{ID: "twr", FreqHz: 118_100_000, Mode: "am", Enabled: true}
	b, _ := json.Marshal(c)
	if strings.Contains(string(b), "diversity") {
		t.Fatalf("off is written: %s", b)
	}
	c.Diversity = true
	b, _ = json.Marshal(c)
	var back config.Channel
	if err := json.Unmarshal(b, &back); err != nil || !back.Diversity || !strings.Contains(string(b), `"diversity":true`) {
		t.Fatalf("%s → %+v (%v)", b, back, err)
	}
}

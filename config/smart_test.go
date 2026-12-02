package config

import (
	"encoding/json"
	"testing"
)

// The switches of discovery, voice-activity detection and RF health: absent means the documented default, nothing is
// written for a default, ranges are validated, and an emergency watch channel is never filtered by VAD.
func TestSmartWatchDefaultsAndVAD(t *testing.T) {
	c := Default()
	w := c.Watch
	if !w.DiscoveryOn() || w.MinHits() != 3 || w.VAD || !w.RFHealthOn() || w.RiseDB() != 6 || w.RiseMinutes() != 10 {
		t.Fatalf("defaults %+v", w)
	}
	b, _ := json.Marshal(w)
	if s := string(b); s != "{}" {
		t.Fatalf("defaults written: %s", s)
	}
	twr := Channel{ID: "twr", FreqHz: 118_100_000}
	guard := Channel{ID: "emg", FreqHz: 121_500_000}
	if c.VADOn(twr) || c.VADOn(guard) {
		t.Fatal("VAD on by default")
	}
	c.Watch.VAD = true
	if !c.VADOn(twr) || c.VADOn(guard) {
		t.Fatal("watch.vad: the ordinary channel follows it, the guard channel never")
	}
	off, on := false, true
	twr.VAD = &off
	guard.VAD = &on
	if c.VADOn(twr) || c.VADOn(guard) {
		t.Fatal("the channel's own switch, and never on a watch channel")
	}

	bad := Default()
	bad.Watch.DiscoveryMinHits = -1
	bad.Watch.RFHealthRiseDB = 41
	bad.Watch.RFHealthMinutes = 1441
	err := bad.Validate()
	ve, ok := err.(*ValidationError)
	if !ok || len(ve.Errors) != 3 {
		t.Fatalf("validation %v", err)
	}
}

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

// station: the antenna position of the nearby-airport suggestions, validated like a channel's area.
func TestStationValidation(t *testing.T) {
	for _, st := range []Station{{Lat: 91}, {Lat: -91}, {Lon: 181}, {Lon: -181}, {Lat: 1, Lon: 1, RadiusKm: -1}, {Lat: 1, Lon: 1, RadiusKm: 301}} {
		c := Default()
		c.Station = &st
		if c.Validate() == nil {
			t.Errorf("accepted %+v", st)
		}
	}
	c := Default()
	c.Station = &Station{Lat: -23.4, Lon: -46.5, RadiusKm: 80}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if Default().Station != nil {
		t.Error("the default has a station")
	}
}

// transcription: threads, queue age, model names and language codes are validated; the zero values are the defaults.
func TestTranscriptionValidation(t *testing.T) {
	bad := []Transcription{{Mode: "local", Threads: -1}, {Mode: "local", Threads: 65}, {Mode: "local", MaxAgeH: 169},
		{Mode: "local", Model: "Base Model"}, {Mode: "local", Language: "portuguese"}, {Mode: "remote"}}
	for _, tr := range bad {
		c := Default()
		c.Transcription = tr
		if c.Validate() == nil {
			t.Errorf("accepted %+v", tr)
		}
	}
	good := []Transcription{{Mode: "local", Model: "auto", Language: "auto"}, {Mode: "local", Model: "small", Language: "pt", Threads: 2, MaxAgeH: 12},
		{Mode: "local", Model: "/opt/models/ggml-base-q5_1.bin", Binary: "/opt/whisper/whisper-server"},
		{Mode: "remote", URL: "http://10.0.0.2:8080", Model: "large-v3"}, {Mode: "off"}}
	for _, tr := range good {
		c := Default()
		c.Transcription = tr
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", tr, err)
		}
	}
}

// transcription.keywords: at most MaxKeywords, each 1..MaxKeywordLen characters; the built-in phrases are on unless said.
func TestTranscriptionKeywordsValidation(t *testing.T) {
	long := make([]rune, MaxKeywordLen+1)
	for i := range long {
		long[i] = 'a'
	}
	many := make([]string, MaxKeywords+1)
	for i := range many {
		many[i] = "w"
	}
	for name, kw := range map[string][]string{"blank": {" "}, "long": {string(long)}, "many": many} {
		c := Default()
		c.Transcription.Keywords = kw
		if err := c.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	c := Default()
	c.Transcription.Keywords = []string{"MAYDAY", "TAM3054", "emergência"}
	if err := c.Validate(); err != nil {
		t.Errorf("good words: %v", err)
	}
	off := false
	if !c.Transcription.BuiltinKeywordsOn() || (Transcription{KeywordsBuiltin: &off}).BuiltinKeywordsOn() {
		t.Error("BuiltinKeywordsOn")
	}
}

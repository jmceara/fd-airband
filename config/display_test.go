package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// The display section (levels of the web interface): absent by default and not written, auto/manual, the four
// values within their ranges, and the waterfall's two levels at least 10 dB apart (also against the defaults).
func TestDisplayLevelsValidation(t *testing.T) {
	c := Default()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"display"`) {
		t.Fatalf("an empty display section is written: %s", b)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	n := func(v int) *int { return &v }
	ok := Default()
	ok.Display = Display{Levels: LevelsManual, SpectrumTopDB: n(-20), SpectrumRangeDB: n(100), WaterfallMinDB: n(-100), WaterfallMaxDB: n(-50)}
	if err := ok.Validate(); err != nil {
		t.Fatalf("manual levels: %v", err)
	}
	round, err := Decode(mustJSON(t, ok))
	if err != nil || round.Display.Levels != LevelsManual || *round.Display.WaterfallMaxDB != -50 {
		t.Fatalf("round trip: %+v %v", round.Display, err)
	}
	cases := map[string]Display{
		"display.levels":            {Levels: "loud"},
		"display.spectrum_top_db":   {SpectrumTopDB: n(21)},
		"display.spectrum_range_db": {SpectrumRangeDB: n(19)},
		"display.waterfall_min_db":  {WaterfallMinDB: n(-161)},
		"display.waterfall_max_db":  {WaterfallMinDB: n(-60), WaterfallMaxDB: n(-55)},
	}
	for path, d := range cases {
		bad := Default()
		bad.Display = d
		err := bad.Validate()
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v", path, err)
		}
	}
	// only the minimum given: checked against the default maximum (-45)
	bad := Default()
	bad.Display = Display{WaterfallMinDB: n(-50)}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "display.waterfall_max_db") {
		t.Fatalf("min against the default max: %v", err)
	}
}

func mustJSON(t *testing.T, c *Config) []byte {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

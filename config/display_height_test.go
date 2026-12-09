package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// The waterfall height the operator dragged is kept in this application's own configuration (display), within
// 80..1400 pixels, survives a round trip and is never written while absent.
func TestDisplayWaterfallHeight(t *testing.T) {
	n := func(v int) *int { return &v }
	b, err := json.Marshal(Default())
	if err != nil || strings.Contains(string(b), "waterfall_height_px") {
		t.Fatalf("an absent height is written: %s %v", b, err)
	}
	c := Default()
	c.Display.WaterfallHeightPx = n(320)
	if err := c.Validate(); err != nil {
		t.Fatalf("valid height: %v", err)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(raw)
	if err != nil || back.Display.WaterfallHeightPx == nil || *back.Display.WaterfallHeightPx != 320 {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	// a second configuration (another application's file) is not touched by this one
	other := Default()
	if other.Display.WaterfallHeightPx != nil {
		t.Fatal("the height leaked into a fresh configuration")
	}
	for _, v := range []int{79, 1401} {
		bad := Default()
		bad.Display.WaterfallHeightPx = n(v)
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "display.waterfall_height_px") {
			t.Errorf("height %d: %v", v, err)
		}
	}
}

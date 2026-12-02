package watch

import (
	"context"
	"math"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

func ptrB(v bool) *bool { return &v }
func ptrI(v int) *int   { return &v }

func ch(id string, hz int64) config.Channel {
	return config.Channel{ID: id, Label: id, FreqHz: hz, Mode: "am", Enabled: true, Squelch: config.Squelch{Mode: "auto"}}
}

func TestWatchOn_ByFrequencyUnlessSaid(t *testing.T) {
	cases := []struct {
		c    config.Channel
		want bool
	}{
		{ch("a", 121_500_000), true},
		{ch("b", 243_000_000), true},
		{ch("c", 118_100_000), false},
	}
	off := ch("d", 121_500_000)
	off.Watch = ptrB(false)
	on := ch("e", 119_000_000)
	on.Watch = ptrB(true)
	cases = append(cases, struct {
		c    config.Channel
		want bool
	}{off, false}, struct {
		c    config.Channel
		want bool
	}{on, true})
	for _, c := range cases {
		if got := c.c.WatchOn(); got != c.want {
			t.Errorf("%s: WatchOn %v, want %v", c.c.ID, got, c.want)
		}
	}
}

// The forced recording covers the enabled watch channels no file output
// records, and disappears with the switch.
func TestForcedOutput(t *testing.T) {
	c := config.Default()
	c.Channels = []config.Channel{ch("emg", 121_500_000), ch("uhf", 243_000_000), ch("twr", 118_100_000)}
	out, ok := ForcedOutput(c, "/data/emergency")
	if !ok || out.Type != "file" || !out.Enabled || out.File == nil || !out.File.PerTransmission ||
		out.File.Dir != "/data/emergency" || len(out.Sources) != 2 || out.Sources[0] != "emg" || out.Sources[1] != "uhf" {
		t.Fatalf("forced output %+v (%v)", out, ok)
	}
	// One is already recorded by the operator's file output: only the other is forced.
	c.Outputs = []config.Output{{ID: "rec", Type: "file", Enabled: true, Sources: []string{"emg"},
		File: &config.FileOut{Dir: "recordings", PerTransmission: true}}}
	if out, ok = ForcedOutput(c, "d"); !ok || len(out.Sources) != 1 || out.Sources[0] != "uhf" {
		t.Fatalf("with emg recorded: %+v (%v)", out, ok)
	}
	// A disabled output records nothing.
	c.Outputs[0].Enabled = false
	if out, ok = ForcedOutput(c, "d"); !ok || len(out.Sources) != 2 {
		t.Fatalf("with the output off: %+v (%v)", out, ok)
	}
	c.Channels[1].Enabled = false
	if out, ok = ForcedOutput(c, "d"); !ok || len(out.Sources) != 1 {
		t.Fatalf("with uhf disabled: %+v", out)
	}
	c.Watch.Emergency = ptrB(false)
	if _, ok = ForcedOutput(c, "d"); ok {
		t.Fatal("the switch is off: nothing forced")
	}
	c.Watch.Emergency = nil
	c.Channels = c.Channels[2:]
	if _, ok = ForcedOutput(c, "d"); ok {
		t.Fatal("no watch channel: nothing forced")
	}
}

// Every emergency event reaches the sink as an Alert with the channel's
// label; other events do not, and a panicking sink does not stop the watch.
func TestEmergency_ForwardsAlerts(t *testing.T) {
	var got []Alert
	calls := 0
	e := NewEmergency(func(a Alert) {
		calls++
		if calls == 1 {
			panic("sink failure")
		}
		got = append(got, a)
	}, func(id string) string { return "Guard " + id }, nil)
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ev := make(chan engine.Event, 8)
	ev <- engine.Event{Kind: engine.EventEmergency, Channel: "emg", Open: true, Time: at, FreqHz: 121_500_000}
	ev <- engine.Event{Kind: engine.EventSquelch, Channel: "emg", Open: true, Time: at}
	ev <- engine.Event{Kind: engine.EventEmergency, Channel: "emg", Open: true, Time: at, FreqHz: 121_500_000, LevelDB: -40}
	ev <- engine.Event{Kind: engine.EventEmergency, Channel: "emg", Time: at.Add(3 * time.Second), FreqHz: 121_500_000,
		Duration: 3 * time.Second}
	close(ev)
	e.Run(context.Background(), ev)
	if len(got) != 2 || !got[0].Open || got[0].Label != "Guard emg" || got[0].FreqHz != 121_500_000 || got[0].LevelDB != -40 ||
		got[1].Open || got[1].Duration != 3*time.Second {
		t.Fatalf("alerts %+v", got)
	}
	if sent, failed := e.Stats(); sent != 2 || failed != 1 {
		t.Fatalf("stats %d/%d", sent, failed)
	}
}

func TestDistanceKm(t *testing.T) {
	// One degree of latitude is ~111.2 km.
	if d := DistanceKm(-23, -46, -22, -46); math.Abs(d-111.19) > 0.1 {
		t.Fatalf("1° of latitude = %.2f km", d)
	}
	if d := DistanceKm(10, 20, 10, 20); d != 0 {
		t.Fatalf("same point = %v", d)
	}
}

// fakeCache is the host's aircraft cache in a test.
type fakeCache struct {
	list       []Aircraft
	lat, lon   float64
	hasStation bool
}

func (f fakeCache) Aircraft() []Aircraft { return f.list }
func (f fakeCache) Station() (float64, float64, bool) {
	return f.lat, f.lon, f.hasStation
}

// Near keeps the aircraft inside the radius with a recent position, lowest
// first (unknown altitude last), then nearest.
func TestNear_FiltersAndOrders(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lat, lon := -23.43, -46.47
	north := func(km float64) float64 { return lat + km/111.19 }
	list := []Aircraft{
		{Hex: "a1", Callsign: "high ", Lat: north(5), Lon: lon, AltFt: ptrI(9000), Seen: at},
		{Hex: "a2", Callsign: "low", Lat: north(20), Lon: lon, AltFt: ptrI(1500), Seen: at.Add(-10 * time.Second)},
		{Hex: "a3", Callsign: "lownear", Lat: north(3), Lon: lon, AltFt: ptrI(1500)},
		{Hex: "a4", Callsign: "noalt", Lat: north(1), Lon: lon},
		{Hex: "a5", Callsign: "far", Lat: north(80), Lon: lon, AltFt: ptrI(100), Seen: at},
		{Hex: "a6", Callsign: "stale", Lat: north(2), Lon: lon, AltFt: ptrI(100), Seen: at.Add(-2 * time.Minute)},
		{Hex: "a7", Callsign: "noposition", AltFt: ptrI(100)},
	}
	got := Near(list, lat, lon, 50, at)
	want := []string{"LOWNEAR", "LOW", "HIGH", "NOALT"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].Callsign != w {
			t.Fatalf("order: %+v, want %v", got, want)
		}
	}
	if got[0].Hex != "A3" || math.Abs(got[0].DistKm-3) > 0.1 {
		t.Fatalf("first %+v", got[0])
	}
}

// The correlator uses the channel's area, falls back to the station
// position, and answers nothing when switched off or without a position.
func TestCorrelator_AreaStationAndSwitch(t *testing.T) {
	cfg := config.Default()
	twr := ch("twr", 118_100_000)
	twr.Area = &config.Area{Lat: -23.0, Lon: -46.0, RadiusKm: 10}
	cfg.Channels = []config.Channel{twr, ch("app", 119_000_000)}
	src := fakeCache{list: []Aircraft{
		{Hex: "a1", Lat: -23.05, Lon: -46.0, AltFt: ptrI(2000)}, // ~5.6 km from the tower
		{Hex: "a2", Lat: -24.0, Lon: -47.0, AltFt: ptrI(3000)},  // at the station
	}, lat: -24.0, lon: -47.0, hasStation: true}
	c := NewCorrelator(src, func() *config.Config { return cfg })
	now := time.Now()
	if got := c.Nearby("twr", now); len(got) != 1 || got[0].Hex != "A1" {
		t.Fatalf("tower area: %+v", got)
	}
	if got := c.Nearby("app", now); len(got) != 1 || got[0].Hex != "A2" {
		t.Fatalf("station fallback: %+v", got)
	}
	if got := c.Nearby("nope", now); got != nil {
		t.Fatalf("unknown channel: %+v", got)
	}
	src.hasStation = false
	c = NewCorrelator(src, func() *config.Config { return cfg })
	if got := c.Nearby("app", now); got != nil {
		t.Fatalf("no area and no station: %+v", got)
	}
	cfg.Watch.Aircraft = ptrB(false)
	if got := c.Nearby("twr", now); got != nil {
		t.Fatalf("switched off: %+v", got)
	}
	if NewCorrelator(nil, func() *config.Config { return cfg }) != nil {
		t.Fatal("no source: no correlator")
	}
	var none *Correlator
	if none.Nearby("twr", now) != nil {
		t.Fatal("a nil correlator answers nothing")
	}
}

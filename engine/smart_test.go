package engine

import (
	"sync"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/discover"
)

// closes counts the Closed audio blocks per channel: kept (a recording) and dropped (Short).
type closes struct {
	mu   sync.Mutex
	kept map[string]int
	drop map[string]int
}

func newCloses() *closes { return &closes{kept: map[string]int{}, drop: map[string]int{}} }

func (c *closes) sink() AudioSink {
	return sinkFunc(func(a AudioBlock) {
		if !a.Closed {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if a.Short {
			c.drop[a.Channel]++
		} else {
			c.kept[a.Channel]++
		}
	})
}

func (c *closes) get(ch string) (kept, drop int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kept[ch], c.drop[ch]
}

// Inside the tuned window, a carrier that comes and goes on a frequency no channel has is suggested with how often it
// was heard; the configured channel's own carrier, a one-off and a carrier that never stops are not.
func TestEngine_DiscoveryFindsRecurringCarrier(t *testing.T) {
	checkGoroutines(t)
	const twr, other, once, birdie = 118_900_000, 118_925_000, 118_875_000, 118_858_333
	dev := newSynth("d0", testRate, 2048,
		carrier{freqHz: twr, amp: 0.05, toneHz: 800, from: 0.5, to: 1.5, periodS: 3},
		carrier{freqHz: other, amp: 0.05, toneHz: 600, from: 1.5, to: 2.5, periodS: 3},
		carrier{freqHz: once, amp: 0.05, toneHz: 600, from: 4, to: 5},
		carrier{freqHz: birdie, amp: 0.02, alwaysOnline: true})
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("twr", twr)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "13 s of stream", func() bool { return k.at("d0") >= 13*time.Second })
	now := time.Unix(0, 1_700_000_000_000_000_000).Add(13 * time.Second)
	all := e.Discovered(now)
	got := discover.Suggest(all, []int64{twr}, 3)
	if len(got) != 1 || got[0].FreqHz != other || got[0].Hits < 4 || got[0].Hits > 5 || got[0].Devices[0] != "d0" {
		t.Fatalf("suggestions %+v (heard %+v)", got, all)
	}
	for _, x := range all {
		if x.FreqHz == once && x.Hits != 1 || x.FreqHz == birdie && x.Hits != 1 {
			t.Fatalf("one-off or birdie counted %+v", x)
		}
	}
	// Switched off, nothing more is counted.
	off := false
	cfg.Watch.Discovery = &off
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "a block after the switch", func() bool { return k.at("d0") >= 14*time.Second })
	hits := discover.Suggest(e.Discovered(now), []int64{twr}, 1)[0].Hits
	k.waitFor(t, "two more transmissions", func() bool { return k.at("d0") >= 21*time.Second })
	if h := discover.Suggest(e.Discovered(now), []int64{twr}, 1)[0].Hits; h != hits {
		t.Fatalf("counted while off: %d → %d", hits, h)
	}
	if !e.DismissDiscovered(other) {
		t.Fatal("dismiss")
	}
	for _, x := range discover.Suggest(e.Discovered(now), []int64{twr}, 1) {
		if x.FreqHz == other {
			t.Fatal("a dismissed frequency is still suggested")
		}
	}
}

// A diversity channel puts a second dongle on the same window: what both hear counts once.
func TestEngine_DiscoveryCountsOnceAcrossDiversityDongles(t *testing.T) {
	checkGoroutines(t)
	const twr, other = 118_900_000, 118_925_000
	cs := []carrier{{freqHz: twr, amp: 0.05, toneHz: 800, from: 0.5, to: 1.5, periodS: 3},
		{freqHz: other, amp: 0.05, toneHz: 600, from: 1.5, to: 2.5, periodS: 3}}
	d0, d1 := newSynth("d0", testRate, 2048, cs...), newSynth("d1", testRate, 2048, cs...)
	e, k := newEngine(t, Options{Opener: synthOpener(d0, d1), Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "d0", "d1")
	ch := channel("twr", twr)
	ch.Diversity = true
	cfg.Channels = []config.Channel{ch}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "13 s on both", func() bool { return k.at("d0") >= 13*time.Second && k.at("d1") >= 13*time.Second })
	now := time.Unix(0, 1_700_000_000_000_000_000).Add(13 * time.Second)
	got := discover.Suggest(e.Discovered(now), []int64{twr}, 3)
	if len(got) != 1 || got[0].Hits < 4 || got[0].Hits > 5 || len(got[0].Devices) != 2 {
		t.Fatalf("suggestions %+v", got)
	}
}

// With voice-activity detection on, an empty carrier opening is neither recorded nor counted (its close is Short and
// NoVoice), a speech-modulated one is kept, and an emergency watch channel keeps every opening.
func TestEngine_VADDropsEmptyCarrierKeepsVoiceAndEmergency(t *testing.T) {
	checkGoroutines(t)
	const empty, voice, guard = 118_875_000, 118_900_000, 118_925_000
	dev := newSynth("d0", testRate, 2048,
		carrier{freqHz: empty, amp: 0.05, from: 1, to: 3, periodS: 4},
		carrier{freqHz: voice, amp: 0.05, speech: true, from: 1, to: 3, periodS: 4},
		carrier{freqHz: guard, amp: 0.05, from: 1, to: 3, periodS: 4})
	cl := newCloses()
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4, Audio: cl.sink()})
	ev, cancel := e.Subscribe(1024)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Watch.VAD = true
	on := true
	g := channel("grd", guard)
	g.Watch = &on
	cfg.Channels = []config.Channel{channel("empty", empty), channel("voice", voice), g}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "three transmissions each", func() bool {
		ke, de := cl.get("empty")
		kv, _ := cl.get("voice")
		kg, _ := cl.get("grd")
		return ke+de >= 3 && kv >= 3 && kg >= 3
	})
	if kept, drop := cl.get("empty"); kept != 0 || drop < 3 {
		t.Errorf("empty carrier: %d kept, %d dropped", kept, drop)
	}
	if _, drop := cl.get("voice"); drop != 0 {
		t.Errorf("voice: %d dropped", drop)
	}
	if _, drop := cl.get("grd"); drop != 0 {
		t.Errorf("emergency watch: %d dropped", drop)
	}
	novoice := map[string]int{}
	for len(ev) > 0 {
		if x := <-ev; x.Kind == EventSquelch && !x.Open && x.NoVoice {
			if !x.Short {
				t.Fatalf("NoVoice without Short: %+v", x)
			}
			novoice[x.Channel]++
		}
	}
	if novoice["empty"] < 3 || novoice["voice"] != 0 || novoice["grd"] != 0 {
		t.Errorf("no-voice closes %v", novoice)
	}
	if c := chanMetrics(e, "empty"); !c.VAD || c.NoVoice < 3 || c.Transmissions != 0 {
		t.Errorf("metrics %+v", c)
	}
	if c := chanMetrics(e, "grd"); c.VAD {
		t.Errorf("emergency channel judged: %+v", c)
	}
	// The channel's own switch overrides watch.vad.
	off := false
	cfg.Channels[0].VAD = &off
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "the switch", func() bool { return !chanMetrics(e, "empty").VAD })
	before, _ := cl.get("empty")
	k.waitFor(t, "a kept empty carrier", func() bool { kept, _ := cl.get("empty"); return kept > before })
}

// A diversity channel is judged once, on the combined stream.
func TestEngine_VADDiversityJudgesOnce(t *testing.T) {
	checkGoroutines(t)
	const f = 118_900_000
	d0 := newSynth("d0", testRate, 2048, carrier{freqHz: f, amp: 0.05, from: 1, to: 3, periodS: 4})
	d1 := newSynth("d1", testRate, 2048, carrier{freqHz: f, amp: 0.04, from: 1, to: 3, periodS: 4})
	cl := newCloses()
	e, k := newEngine(t, Options{Opener: synthOpener(d0, d1), Lossless: true, QueueBlocks: 4, Audio: cl.sink()})
	ev, cancel := e.Subscribe(1024)
	defer cancel()
	cfg := baseConfig(testRate, "d0", "d1")
	ch := channel("twr", f)
	ch.Diversity = true
	on := true
	ch.VAD = &on
	cfg.Channels = []config.Channel{ch}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "three openings", func() bool { k0, d := cl.get("twr"); return k0+d >= 3 })
	if kept, _ := cl.get("twr"); kept != 0 {
		t.Errorf("%d empty openings kept", kept)
	}
	opens, nv := 0, 0
	for len(ev) > 0 {
		x := <-ev
		if x.Kind != EventSquelch {
			continue
		}
		if x.Open {
			opens++
		} else if x.NoVoice {
			nv++
		}
	}
	if nv < opens-1 || nv > opens {
		t.Errorf("%d no-voice closes for %d openings", nv, opens)
	}
	if c := chanMetrics(e, "twr"); !c.VAD || c.NoVoice < 3 {
		t.Errorf("metrics %+v", c)
	}
}

func rfEvents(ev <-chan Event, into map[string][]Event) {
	for {
		select {
		case x := <-ev:
			if x.Kind == EventRFHealth {
				into[x.Channel] = append(into[x.Channel], x)
			}
		default:
			return
		}
	}
}

// The noise floor stepping up by 12 dB (interference) raises the RF-health alarm for the dongle and for the channel.
func TestEngine_RFHealthAlarmsOnStepRise(t *testing.T) {
	checkGoroutines(t)
	const f = 118_900_000
	dev := newSynth("d0", testRate, 2048, carrier{freqHz: f, amp: 0.05, toneHz: 800, from: 1, to: 1.5, periodS: 5})
	dev.noiseStep, dev.noiseStepAt = 4, 8
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4,
		rfBucket: 500 * time.Millisecond, rfSettle: 2 * time.Second})
	ev, cancel := e.Subscribe(1024)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Watch.RFHealthMinutes = 1
	cfg.Channels = []config.Channel{channel("twr", f)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	got := map[string][]Event{}
	k.waitFor(t, "8 s of quiet floor", func() bool { rfEvents(ev, got); return k.at("d0") >= 8*time.Second })
	if len(got) != 0 {
		t.Fatalf("alarm before the rise: %+v", got)
	}
	if rf := devMetrics(e, "d0").RF; rf == nil || !rf.Ready || rf.Alarm || rf.FloorDB > -30 {
		t.Fatalf("device rf %+v", rf)
	}
	k.waitFor(t, "the alarms", func() bool { rfEvents(ev, got); return len(got[""]) > 0 && len(got["twr"]) > 0 })
	for ch, l := range got {
		x := l[0]
		if x.State != "rise" || x.ValueDB < 6 || x.Device != "d0" {
			t.Fatalf("%q: %+v", ch, x)
		}
		if s := x.Time.Sub(time.Unix(0, 1_700_000_000_000_000_000)); s < 8*time.Second {
			t.Fatalf("%q alarmed at %v", ch, s)
		}
	}
	if rf := devMetrics(e, "d0").RF; rf == nil || !rf.Alarm {
		t.Fatalf("device rf after the rise %+v", rf)
	}
}

// Smart gain stepping an 8-bit dongle up by 10 dB lifts its floor by design: no RF-health alarm. The noise first sits
// well above the ADC's (no step), drops at 30 s (a quieter band: the floor falls, never an alarm), and the next 10 s
// window steps the gain up at 40 s — after the trends have a baseline, so without the rebase the step would alarm.
func TestEngine_RFHealthIgnoresSmartGainStep(t *testing.T) {
	checkGoroutines(t)
	const f = 118_900_000
	dev := newSynth("d0", testRate, 4096)
	dev.cu8, dev.gains, dev.noise = true, []float64{0, 10, 20, 30, 40}, 0.001 // −27 dBFS at 30 dB
	dev.noiseStep, dev.noiseStepAt = 0.1, 30                                  // −47 dBFS: under the ADC noise + 15 dB
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4,
		rfBucket: 500 * time.Millisecond, rfSettle: 25 * time.Second, gainStart: 30})
	ev, cancel := e.Subscribe(1024)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Watch.RFHealthMinutes = 1
	cfg.Watch.RFHealthRiseDB = 3
	cfg.Channels = []config.Channel{channel("twr", f)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	got := map[string][]Event{}
	stepped := false
	k.waitFor(t, "80 s of stream", func() bool {
		for {
			select {
			case x := <-ev:
				switch x.Kind {
				case EventGain:
					stepped = stepped || x.State == "floor"
				case EventRFHealth:
					got[x.Channel] = append(got[x.Channel], x)
				}
				continue
			default:
			}
			break
		}
		return k.at("d0") >= 80*time.Second
	})
	if !stepped {
		t.Fatalf("no smart-gain step up (gain %+v)", devMetrics(e, "d0").Gain)
	}
	if len(got) != 0 {
		t.Fatalf("a gain step taken for interference: %+v", got)
	}
	if rf := devMetrics(e, "d0").RF; rf == nil || !rf.Ready {
		t.Fatalf("device rf %+v", rf)
	}
}

// With a minimum audio time, a speech-modulated opening shorter than it is judged "no voice"; the same
// opening is kept with no minimum. Changing watch.vad_min_voice_ms reaches the running chain.
func TestEngine_VADMinVoiceTimeDropsShortSpeech(t *testing.T) {
	checkGoroutines(t)
	const voice = 118_900_000
	dev := newSynth("d0", testRate, 2048, carrier{freqHz: voice, amp: 0.05, speech: true, from: 1, to: 3, periodS: 4})
	cl := newCloses()
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4, Audio: cl.sink()})
	cfg := baseConfig(testRate, "d0")
	cfg.Watch.VAD = true
	long := 10_000 // a 2 s transmission is shorter than 10 s
	cfg.Watch.VADMinVoiceMs = &long
	cfg.Channels = []config.Channel{channel("voice", voice)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "three dropped", func() bool { _, drop := cl.get("voice"); return drop >= 3 })
	if kept, _ := cl.get("voice"); kept != 0 {
		t.Errorf("%d short openings kept with a 10 s minimum", kept)
	}
	none := 0
	cfg.Watch.VADMinVoiceMs = &none
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "a kept opening after the minimum was lifted", func() bool { kept, _ := cl.get("voice"); return kept >= 1 })
}

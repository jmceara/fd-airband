package engine

import (
	"sync"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

type iqSinkFunc func(IQBlock)

func (f iqSinkFunc) IQ(b IQBlock) { f(b) }

// A transmission on a watch channel (121.500 MHz by default) publishes an
// emergency event after its squelch event, with the frequency; an ordinary
// channel does not, nor does a watch channel once the watch is off. The IQ
// sink sees the channel's baseband with the opening marked.
func TestEngine_EmergencyWatchEventsAndIQ(t *testing.T) {
	checkGoroutines(t)
	const guard, twr = 121_500_000, 121_550_000
	dev := newSynth("d0", testRate, 2048,
		carrier{freqHz: guard, amp: 0.1, toneHz: 1000, from: 1, to: 2, periodS: 3},
		carrier{freqHz: twr, amp: 0.1, toneHz: 700, from: 1, to: 2, periodS: 3})
	var mu sync.Mutex
	firsts := map[string]int{}
	var rate float64
	var freq int64
	e, k := newEngine(t, Options{Opener: synthOpener(dev), Lossless: true, QueueBlocks: 4,
		IQ: iqSinkFunc(func(b IQBlock) {
			mu.Lock()
			defer mu.Unlock()
			if b.First {
				firsts[b.Channel]++
			}
			if b.Channel == "emg" {
				rate, freq = b.Rate, b.FreqHz
			}
		})})
	ev, cancel := e.Subscribe(256)
	defer cancel()
	cfg := baseConfig(testRate, "d0")
	cfg.Channels = []config.Channel{channel("emg", guard), channel("twr", twr)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	var emg []Event
	sq := map[string]int{}
	drain := func() {
		for {
			select {
			case x := <-ev:
				switch x.Kind {
				case EventEmergency:
					emg = append(emg, x)
				case EventSquelch:
					sq[x.Channel]++
				}
				continue
			default:
			}
			return
		}
	}
	k.waitFor(t, "two transmissions on both channels", func() bool {
		drain()
		return sq["emg"] >= 4 && sq["twr"] >= 4
	})
	if len(emg) < 4 {
		t.Fatalf("%d emergency events for %d squelch events", len(emg), sq["emg"])
	}
	for i, x := range emg {
		if x.Channel != "emg" || x.FreqHz != guard || x.Open != (i%2 == 0) {
			t.Fatalf("emergency event %d: %+v", i, x)
		}
	}
	mu.Lock()
	if firsts["emg"] < 2 || firsts["twr"] < 2 || rate < 8000 || freq != guard {
		t.Errorf("IQ sink: openings %v, rate %.0f, freq %d", firsts, rate, freq)
	}
	mu.Unlock()

	// The switch off: squelch events go on, emergency events stop.
	off := false
	cfg.Watch.Emergency = &off
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	drain()
	before, seen := len(emg), sq["emg"]
	k.waitFor(t, "two more transmissions", func() bool {
		drain()
		return sq["emg"] >= seen+4
	})
	// One event may have been published by a block in flight while Apply ran.
	if len(emg) > before+1 {
		t.Fatalf("%d emergency events with the watch off", len(emg)-before)
	}
}

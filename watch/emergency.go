// Package watch holds the receiver's automatic watches: the emergency watch
// (an alert and a forced recording for every opening on a guard frequency) and
// the "who was on the air" correlation (the aircraft near a channel's area when
// a transmission opens, from positions the host supplies).
//
// Nothing here opens a device or a socket: the engine marks the openings of
// watch channels (engine.EventEmergency), Emergency hands them to the host,
// ForcedOutput describes the recording, and Correlator answers the activity
// log from the host's aircraft snapshot.
package watch

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/engine"
)

// Alert is one opening or closing on an emergency watch channel.
type Alert struct {
	Channel  string        `json:"channel"`
	Label    string        `json:"label"`
	Device   string        `json:"device,omitempty"`
	FreqHz   int64         `json:"freq_hz"`
	Open     bool          `json:"open"`
	At       time.Time     `json:"at"`
	Duration time.Duration `json:"duration,omitempty"` // close: length without the hang time
	Short    bool          `json:"short,omitempty"`    // close: shorter than the minimum transmission
	Cut      bool          `json:"cut,omitempty"`      // close: forced because the scan moved away
	LevelDB  float64       `json:"level_db"`
	SNRDB    float64       `json:"snr_db"`
}

// AlertSink receives the alerts (MQTT, webhook, … in the host). It runs on the
// Emergency goroutine and should return quickly; a panic is recovered.
type AlertSink func(Alert)

// Emergency forwards the engine's emergency events to an AlertSink.
type Emergency struct {
	sink  AlertSink
	label func(channel string) string
	logf  func(format string, args ...any)

	sent, failed atomic.Uint64
}

// NewEmergency returns a forwarder to sink; label names a channel (nil = its id).
func NewEmergency(sink AlertSink, label func(channel string) string, logf func(string, ...any)) *Emergency {
	if label == nil {
		label = func(id string) string { return id }
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Emergency{sink: sink, label: label, logf: logf}
}

// Run consumes events (engine.Subscribe) until ctx ends or events closes.
func (e *Emergency) Run(ctx context.Context, events <-chan engine.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.Kind == engine.EventEmergency {
				e.deliver(AlertOf(ev, e.label(ev.Channel)))
			}
		}
	}
}

// Stats are the alerts delivered and the ones whose sink panicked.
func (e *Emergency) Stats() (sent, failed uint64) { return e.sent.Load(), e.failed.Load() }

func (e *Emergency) deliver(a Alert) {
	defer func() {
		if p := recover(); p != nil {
			e.failed.Add(1)
			e.logf("airband: emergency alert for %s: %v", a.Channel, p)
		}
	}()
	if e.sink != nil {
		e.sink(a)
		e.sent.Add(1)
	}
}

// AlertOf maps an engine event of a watch channel to an Alert.
func AlertOf(ev engine.Event, label string) Alert {
	if label == "" {
		label = ev.Channel
	}
	return Alert{Channel: ev.Channel, Label: label, Device: ev.Device, FreqHz: ev.FreqHz, Open: ev.Open, At: ev.Time,
		Duration: ev.Duration, Short: ev.Short, Cut: ev.Cut, LevelDB: ev.LevelDB, SNRDB: ev.SNRDB}
}

// Forced recording of the watch channels.
const (
	// ForcedOutputID names the internal file output of the emergency watch.
	ForcedOutputID = "emergency-watch"
	// ForcedMaxAgeDays and ForcedMaxGB bound its directory (the recorder's own
	// retention and free-space guard apply as for any file output).
	ForcedMaxAgeDays = 30
	ForcedMaxGB      = 1.0
)

// ForcedOutput is the file output that records, one file per transmission in
// dir, every enabled watch channel no enabled file output of the configuration
// records already. ok is false when there is nothing to add (the emergency
// watch is off, no watch channel, or all of them are recorded).
func ForcedOutput(c *config.Config, dir string) (out config.Output, ok bool) {
	if c == nil || !c.Watch.EmergencyOn() {
		return out, false
	}
	recorded := map[string]bool{}
	for _, o := range c.Outputs {
		if o.Type == "file" && o.Enabled && o.File != nil {
			for _, s := range o.Sources {
				recorded[s] = true
			}
		}
	}
	var sources []string
	for _, ch := range c.Channels {
		if ch.Enabled && ch.WatchOn() && !recorded[ch.ID] {
			sources = append(sources, ch.ID)
		}
	}
	if len(sources) == 0 {
		return out, false
	}
	slices.Sort(sources)
	return config.Output{ID: ForcedOutputID, Label: "Emergency watch", Type: "file", Enabled: true, Sources: sources,
		File: &config.FileOut{Dir: dir, PerTransmission: true, Format: "wav", MaxAgeDays: ForcedMaxAgeDays,
			MaxGB: ForcedMaxGB}}, true
}

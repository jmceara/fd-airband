// Package output delivers the receiver's audio to the configured outputs:
// N outputs, each with its own type, settings and sources —
// never "everything to everything". The Router is the engine's AudioSink: it
// hands every output only the sources (channel ids, later "mix:<id>") listed in
// its sources, through a bounded queue per output, so a slow, failing or hung
// output never blocks the receiver or another output. Each output runs on its
// own goroutine and restarts on its own with back-off.
//
// Types: "file" (Recorder: WAV per transmission or continuous, retention by
// age/size, disk guard) and the streams "icecast", "soundcard", "udp" and
// "pipe" (Stream: a clock-driven PCM16 stream of the summed sources into an
// external encoder/player process, a UDP socket or the Windows waveOut API).
// Mixers (server-side) are sources "mix:<id>" fed by Mixers.
package output

import (
	"context"
	"time"
)

// Frame is one block of one source's audio handed to an output.
// Samples belong to the router and are valid only during Write.
type Frame struct {
	Source string // channel id or "mix:<mixer id>"
	Device string
	Rate   int
	// Channels is 1 (mono) or 2 (interleaved L,R: a mixer's output).
	Channels int
	Samples  []float32 // ±1 full scale
	Open     bool      // squelch open at the end of the block
	First    bool      // a transmission started in this block
	Closed   bool      // a transmission ended in this block
	Short    bool      // with Closed: shorter than min_tx, not worth keeping
	At       time.Time // capture time; equals the squelch open event's time when First
}

// Output is one configured output. The router calls Start, then Write for
// every frame of its sources and Tick about once a second, all from one
// goroutine, then Stop. Status may be called concurrently from any goroutine.
// An error from Start or Write makes the router stop the output and start it
// again after a back-off.
type Output interface {
	Start(ctx context.Context) error
	Write(f *Frame) error
	Stop() error
	Status() Detail
}

// Ticker is implemented by outputs that need a clock without frames (close
// a recording whose source went silent, rotate a file hourly).
type Ticker interface {
	Tick(now time.Time)
}

// Detail is the type-specific part of an output's live status.
type Detail struct {
	Bytes     uint64 `json:"bytes"`               // written / sent
	Listeners *int   `json:"listeners,omitempty"` // icecast; absent = the server did not say
	// Connected and ConnectedAt: a stream output has its destination open.
	Connected   bool       `json:"connected,omitempty"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	Files       uint64     `json:"files,omitempty"`    // file: recordings completed
	Active      int        `json:"active,omitempty"`   // file: recordings open now
	Skipped     uint64     `json:"skipped,omitempty"`  // file: transmissions not recorded (disk low, short)
	Removed     uint64     `json:"removed,omitempty"`  // file: deleted by retention
	Repeats     uint64     `json:"repeats,omitempty"`  // file: recordings dropped as repeats of an earlier bulletin
	DiskLow     bool       `json:"disk_low,omitempty"` // file: the disk guard says stand down
	Note        string     `json:"note,omitempty"`
}

// DiskGuard is an optional "is there room to write?" signal that an embedding
// application may provide. Low must be cheap: it is read per frame.
type DiskGuard interface {
	Low() bool
}

// Output states shown in Status.State.
const (
	StateRunning     = "running"
	StateStarting    = "starting"
	StateBackoff     = "backoff"     // failed, waiting to restart
	StateDisabled    = "disabled"    // enabled: false
	StateUnsupported = "unsupported" // type not built into this version
	StateStopped     = "stopped"
)

// Status is one output's live status (GET outputs).
type Status struct {
	ID       string    `json:"id"`
	Type     string    `json:"type"`
	Enabled  bool      `json:"enabled"`
	Sources  []string  `json:"sources"`
	State    string    `json:"state"`
	Since    time.Time `json:"since"`
	Frames   uint64    `json:"frames"`   // delivered to Write
	Dropped  uint64    `json:"dropped"`  // queue full or output restarting
	Errors   uint64    `json:"errors"`   // Start/Write failures
	Restarts uint64    `json:"restarts"` // times started after a failure
	LastErr  string    `json:"last_err,omitempty"`
	Detail   Detail    `json:"detail"`
}

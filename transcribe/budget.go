package transcribe

import (
	"math"
	"sync"
	"time"
)

// Budget decides when the transcription worker may use the CPU: reception
// always comes first. It pauses while the receiver loses blocks or the
// machine is busy, and says how many threads Whisper may take.
type Budget struct {
	// Drops returns the receiver's lost-block counter (monotonic) and its DSP load in cores (sum over dongles).
	Drops func() (dropped uint64, loadCores float64)
	// CPU returns the whole machine's busy fraction 0..1 since the last call (ok = false: not measurable here).
	CPU func() (busy float64, ok bool)
	// Cores is the number of CPUs (default runtime.NumCPU via NewBudget).
	Cores int
	// MaxCPU pauses above this busy fraction (default 0.85).
	MaxCPU float64
	// Hold keeps the pause this long after the last reason (default 60 s).
	Hold time.Duration

	mu        sync.Mutex
	lastDrops uint64
	primed    bool
	until     time.Time
	reason    string
}

// Pause reasons.
const (
	ReasonDrops = "drops" // the receiver lost blocks
	ReasonCPU   = "cpu"   // the machine is above MaxCPU
)

// Check samples the counters and reports whether work may run now; reason says why not (the last cause while the
// pause is held).
func (b *Budget) Check(now time.Time) (ok bool, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	hold := b.Hold
	if hold <= 0 {
		hold = time.Minute
	}
	maxCPU := b.MaxCPU
	if maxCPU <= 0 {
		maxCPU = 0.85
	}
	cause := ""
	if b.Drops != nil {
		d, _ := b.Drops()
		if b.primed && d > b.lastDrops {
			cause = ReasonDrops
		}
		b.lastDrops, b.primed = d, true
	}
	if cause == "" && b.CPU != nil {
		if busy, ok := b.CPU(); ok && busy > maxCPU {
			cause = ReasonCPU
		}
	}
	if cause != "" {
		b.until, b.reason = now.Add(hold), cause
	}
	if now.Before(b.until) {
		return false, b.reason
	}
	b.reason = ""
	return true, ""
}

// Threads is how many threads Whisper may use: the cores the receiver's DSP leaves free, minus one, at least one.
func (b *Budget) Threads() int {
	cores := b.Cores
	if cores <= 0 {
		cores = 1
	}
	load := 0.0
	if b.Drops != nil {
		_, load = b.Drops()
	}
	free := int(math.Floor(float64(cores)-load)) - 1
	return max(1, min(free, cores))
}

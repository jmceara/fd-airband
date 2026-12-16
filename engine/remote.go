package engine

import (
	"sync"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/remote"
)

// IsRemote reports whether a configured device is a receiver on another machine, reached by its
// address (rtl_tcp, SpyServer, SDR++ Server, or SoapySDR with a soapy:// address).
func IsRemote(d config.Device) bool {
	switch d.Driver {
	case "rtltcp", "spyserver", "sdrpp":
		return true
	case "soapy":
		return remote.IsRemote(d.URL)
	}
	return false
}

// remoteRate is the stream a remote receiver with fixed stages (a SpyServer's decimations) is asked
// for when it does not offer want exactly: the lightest one that still covers want.
func remoteRate(offered []int, want int) int { return remote.SmallestCovering(offered, want) }

// linkWatch judges the network of a remote receiver from the driver's goroutine (Push): what arrives
// against the nominal rate, and the blocks the driver reports lost on the way. The consumer's own
// drops (ring full) are not the network's and are never counted here.
type linkWatch struct {
	l       *remote.Link
	lastSeq uint64
	haveSeq bool
	onSlow  func(remote.LinkState) // called when the link turns slow (driver goroutine)

	mu sync.Mutex
	st remote.LinkState
}

func newLinkWatch(onSlow func(remote.LinkState)) *linkWatch {
	return &linkWatch{l: remote.NewLink(0), onSlow: onSlow}
}

// observe takes one block as it arrives (rate: the stream's, when the block carries none); it never
// blocks for long and allocates nothing.
func (w *linkWatch) observe(b *driver.Block, at time.Time, rate int) {
	if b.Rate > 0 {
		rate = b.Rate
	}
	var lost uint64
	if w.haveSeq && b.Seq > w.lastSeq+1 {
		lost = b.Seq - w.lastSeq - 1
	}
	w.lastSeq, w.haveSeq = b.Seq, true
	was := w.l.State().Slow
	w.l.Observe(at, b.Len(), lost, rate, b.Format)
	st := w.l.State()
	w.mu.Lock()
	w.st = st
	w.mu.Unlock()
	if st.Slow && !was && w.onSlow != nil {
		w.onSlow(st)
	}
}

// state is the last judgement (Ready false before the first complete window).
func (w *linkWatch) state() remote.LinkState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.st
}

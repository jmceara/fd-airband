package engine

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jmceara/fd-sdr/driver"
)

// GuestPlan asks a device to leave its own window now and then, for Slice of every Period, to receive a window
// around one of CentresHz (each slice the next one) for a guest receiver (the host application's second receiver, package share). The voice channels
// keep priority: a slice never starts while a squelch is open, and a transmission that opens during a slice is
// lost, which is why the plan stays off unless the host turns it on.
type GuestPlan struct {
	CentresHz []int64
	Period    time.Duration
	Slice     time.Duration
}

// GuestKey is the name under which the guest's blocks are published to the share hub.
func GuestKey(device string) string { return device + "#guest" }

// guestSlice is a slice in progress (pipeline goroutine only).
type guestSlice struct {
	plan     *GuestPlan
	centre   int64         // the guest window of this slice
	back     int           // window to return to
	started  time.Duration // stream time the retune was asked
	firstAt  time.Duration // stream time of the first settled block; 0 until then
	received time.Duration // samples of the slice received so far, as time
}

// guestState is what the pipeline keeps for the guest feature.
type guestState struct {
	plan      atomic.Pointer[GuestPlan]
	cur       *guestSlice
	nextAt    time.Duration
	turn      int  // which guest window the next slice takes
	voiceOpen bool // a squelch was open at the end of the last block
}

// blockInfo is what guestStep needs to know about the block in hand.
type blockInfo struct {
	block    *driver.Block
	retuned  bool
	centre   int64
	duration time.Duration
}

// guestSettle bounds how long a retune may take before the slice is given up.
const guestSettle = 2 * time.Second

// Guest errors.
var (
	ErrGuestNoDevice = errors.New("engine: no such running device")
	ErrGuestFixed    = errors.New("engine: the device cannot retune (a recording)")
	ErrGuestBusy     = errors.New("engine: the device already serves a guest")
)

// SetGuest turns the guest plan of a device on (plan != nil) or off. It fails when the device is not running, cannot
// retune, or already serves another guest.
func (e *Engine) SetGuest(device string, plan *GuestPlan) error {
	for _, v := range *e.view.Load() {
		if v.id != device || v.p == nil {
			continue
		}
		if plan == nil {
			v.p.guest.plan.Store(nil)
			return nil
		}
		if v.p.fixedCentre != 0 {
			return ErrGuestFixed
		}
		if len(plan.CentresHz) == 0 {
			return errors.New("engine: a guest plan needs a window")
		}
		if plan.Period <= 0 || plan.Slice <= 0 || plan.Slice >= plan.Period {
			return fmt.Errorf("engine: guest slice %s must be shorter than the period %s", plan.Slice, plan.Period)
		}
		p := *plan
		p.CentresHz = slices.Clone(plan.CentresHz)
		if !v.p.guest.plan.CompareAndSwap(nil, &p) {
			return ErrGuestBusy
		}
		return nil
	}
	return ErrGuestNoDevice
}

// guestStep runs before the normal handling of a block. It returns true when the block was the guest's (or was
// dropped while the dongle moves) and must not reach the voice channels.
func (p *pipeline) guestStep(b blockInfo) bool {
	g := &p.guest
	plan := g.plan.Load()
	now := p.streamTime()
	if g.cur != nil {
		c := g.cur
		switch {
		case plan != c.plan:
			p.endGuest("the guest plan ended")
		case b.retuned || (b.centre != 0 && b.centre != c.centre):
			if now-c.started > guestSettle {
				p.endGuest("the dongle did not settle on the guest window")
			}
			return true
		default:
			if c.firstAt == 0 {
				c.firstAt = now
			}
			c.received += b.duration
			p.e.o.Share.Publish(GuestKey(p.id), b.block)
			if now-c.firstAt >= c.plan.Slice {
				p.endGuest("")
			}
			return true
		}
		return false
	}
	if plan == nil || now < g.nextAt || g.voiceOpen || len(p.active) == 0 || p.e.o.Share == nil {
		return false
	}
	p.beginGuest(plan, now)
	return true
}

func (p *pipeline) beginGuest(plan *GuestPlan, now time.Duration) {
	g := &p.guest
	centre := plan.CentresHz[g.turn%len(plan.CentresHz)]
	g.turn++
	g.nextAt = now + plan.Period
	back := p.window
	p.leaveWindow(true)
	if err := p.dev.SetCenter(centre); err != nil {
		p.e.logf("airband: device %s guest tune %d Hz: %v", p.id, centre, err)
		p.window = -1
		p.setWindow(back)
		return
	}
	p.bank.Reset()
	p.mismatch = 0
	p.tuned = centre
	g.cur = &guestSlice{plan: plan, centre: centre, back: back, started: now}
}

func (p *pipeline) endGuest(why string) {
	g := &p.guest
	c := g.cur
	g.cur = nil
	if why != "" {
		p.e.logf("airband: device %s guest slice ended: %s", p.id, why)
	}
	p.window = -1 // force the rebuild even when the centre is the same
	p.setWindow(c.back)
}

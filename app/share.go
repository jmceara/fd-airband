package app

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jmceara/fd-airband/api"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/share"
)

// Provider returns the receiver's side of the dongle-sharing contract: a host
// application hands it to a second receiver that wants channels on a dongle this
// one already holds. A request is served at once (simultaneously) only when its
// channels lie inside the window the dongle is tuned to and the dongle does not
// scan; otherwise it is refused with the reason.
func (r *Receiver) Provider() share.Provider { return providerOf{r} }

type providerOf struct{ r *Receiver }

// Attach implements share.Provider.
func (p providerOf) Attach(req share.Request) (share.Lease, error) {
	r := p.r
	if r.eng == nil {
		return nil, fmt.Errorf("%w: the voice receiver is not running", share.ErrRefused)
	}
	wins := r.eng.Windows()
	if len(wins) == 0 {
		return nil, fmt.Errorf("%w: the voice receiver has no dongle open", share.ErrRefused)
	}
	reason := "no dongle of the voice receiver covers the requested frequencies"
	for _, w := range wins {
		switch {
		case w.Scanning:
			reason = "the voice receiver scans, so its tuning keeps changing"
		case share.Fits(req.FreqsHz, w.CentreHz, w.Rate):
			return r.addLease(&lease{r: r, sub: r.hub.Subscribe(w.Device, 16), name: req.Name,
				offer: share.Offer{Mode: share.Simultaneous, Device: w.Device, Center: w.CentreHz, Rate: w.Rate}}), nil
		}
	}
	if !req.AllowTimeShare {
		return nil, fmt.Errorf("%w: %s", share.ErrRefused, reason)
	}
	// Taking turns: the dongle leaves the voice window for a slice of every period, never while a squelch is open.
	// Channels too far apart for one window get a window each, one per slice.
	for _, w := range wins {
		groups := share.Group(req.FreqsHz, int64(float64(w.Rate)*share.UsableFraction/2), guestKeepOffHz)
		if len(groups) == 0 {
			continue
		}
		centres := make([]int64, len(groups))
		for i, g := range groups {
			centres[i] = g.Center
		}
		plan := &engine.GuestPlan{CentresHz: centres, Period: GuestPeriod, Slice: GuestSlice}
		if err := r.eng.SetGuest(w.Device, plan); err != nil {
			reason = err.Error()
			continue
		}
		return r.addLease(&lease{r: r, sub: r.hub.Subscribe(engine.GuestKey(w.Device), 16), name: req.Name, guestOn: w.Device,
			offer: share.Offer{Mode: share.TimeShared, Reason: reason, Device: w.Device, Center: centres[0], Centres: centres, Rate: w.Rate}}), nil
	}
	return nil, fmt.Errorf("%w: %s", share.ErrRefused, reason)
}

// guestKeepOffHz keeps a guest's channels away from the receiver's own offset at the centre of its window.
const guestKeepOffHz = 15_000

// Time-sharing takes GuestSlice of every GuestPeriod from the voice receiver's dongle.
var (
	GuestPeriod = 10 * time.Second
	GuestSlice  = 3 * time.Second
)

func (r *Receiver) addLease(l *lease) *lease {
	r.leaseMu.Lock()
	r.leases = append(r.leases, l)
	r.leaseMu.Unlock()
	return l
}

// SharedUse is one consumer of the dongle, for the interface's notice.
type SharedUse struct {
	Name    string `json:"name"`
	Device  string `json:"device"`
	Mode    string `json:"mode"`
	Dropped uint64 `json:"dropped"`
	// Fraction is the share of the time the receiver was really served (measured).
	Fraction float64 `json:"fraction"`
	// Windows is how many windows a time-shared receiver takes turns between: each is heard Fraction/Windows.
	Windows int `json:"windows,omitempty"`
}

// Shared lists the receivers using a dongle of this one.
func (r *Receiver) Shared() []SharedUse {
	r.leaseMu.Lock()
	defer r.leaseMu.Unlock()
	out := make([]SharedUse, 0, len(r.leases))
	for _, l := range r.leases {
		out = append(out, SharedUse{Name: l.name, Device: l.offer.Device, Mode: l.offer.Mode.String(), Dropped: l.sub.Dropped(), Fraction: l.Fraction(), Windows: len(l.offer.Centres)})
	}
	return out
}

func (r *Receiver) sharedUse() []api.SharedUse {
	uses := r.Shared()
	out := make([]api.SharedUse, len(uses))
	for i, u := range uses {
		out[i] = api.SharedUse(u)
	}
	return out
}

type lease struct {
	r     *Receiver
	sub   *share.Sub
	name  string
	offer share.Offer
	// guestOn is the device whose guest plan this lease holds ("" for a simultaneous one).
	guestOn string
	once    sync.Once
}

func (l *lease) Offer() share.Offer           { return l.offer }
func (l *lease) Blocks() <-chan *driver.Block { return l.sub.Blocks() }
func (l *lease) Dropped() uint64              { return l.sub.Dropped() }
func (l *lease) Fraction() float64 {
	if l.offer.Mode == share.Simultaneous {
		return 1
	}
	return l.sub.Fraction()
}
func (l *lease) Close() {
	l.once.Do(func() {
		if l.guestOn != "" {
			_ = l.r.eng.SetGuest(l.guestOn, nil)
		}
		l.sub.Close()
		l.r.leaseMu.Lock()
		l.r.leases = slices.DeleteFunc(l.r.leases, func(x *lease) bool { return x == l })
		l.r.leaseMu.Unlock()
	})
}

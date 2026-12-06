package app

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/jmceara/fd-airband/api"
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
			sub := r.hub.Subscribe(w.Device, 16)
			l := &lease{r: r, sub: sub, name: req.Name,
				offer: share.Offer{Mode: share.Simultaneous, Device: w.Device, Center: w.CentreHz, Rate: w.Rate}}
			r.leaseMu.Lock()
			r.leases = append(r.leases, l)
			r.leaseMu.Unlock()
			return l, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", share.ErrRefused, reason)
}

// SharedUse is one consumer of the dongle, for the interface's notice.
type SharedUse struct {
	Name    string `json:"name"`
	Device  string `json:"device"`
	Mode    string `json:"mode"`
	Dropped uint64 `json:"dropped"`
}

// Shared lists the receivers using a dongle of this one.
func (r *Receiver) Shared() []SharedUse {
	r.leaseMu.Lock()
	defer r.leaseMu.Unlock()
	out := make([]SharedUse, 0, len(r.leases))
	for _, l := range r.leases {
		out = append(out, SharedUse{Name: l.name, Device: l.offer.Device, Mode: l.offer.Mode.String(), Dropped: l.sub.Dropped()})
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
	once  sync.Once
	_     atomic.Bool
}

func (l *lease) Offer() share.Offer           { return l.offer }
func (l *lease) Blocks() <-chan *driver.Block { return l.sub.Blocks() }
func (l *lease) Dropped() uint64              { return l.sub.Dropped() }
func (l *lease) Fraction() float64            { return 1 }
func (l *lease) Close() {
	l.once.Do(func() {
		l.sub.Close()
		l.r.leaseMu.Lock()
		l.r.leases = slices.DeleteFunc(l.r.leases, func(x *lease) bool { return x == l })
		l.r.leaseMu.Unlock()
	})
}

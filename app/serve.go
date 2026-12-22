package app

import (
	"context"
	"net/netip"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-sdr/serve"
)

// startServe starts the rtl_tcp and SpyServer publication of a dongle, when the
// configuration asks for it. The settings are read once, at start. A listener that
// cannot open is logged and the receiver goes on.
func (r *Receiver) startServe(ctx context.Context, c *config.Config) {
	s := c.Serve
	if s.RTLTCP == "" && s.SpyServer == "" {
		return
	}
	dev := s.Device
	if dev == "" { // nothing is chosen for the operator: serve.device names the dongle to publish
		r.o.Logf("airband: serve is configured without a device: nothing is published until serve.device names one")
		return
	}
	var allow []netip.Prefix
	for _, a := range s.Allow {
		if p, err := config.ParseAllow(a); err == nil {
			allow = append(allow, p)
		}
	}
	run := func(name, addr string, serveFn func(context.Context, serve.Listener) error) {
		if addr == "" {
			return
		}
		ln, err := serve.Listen(addr)
		if err != nil {
			r.o.Logf("airband: %s server on %s: %v", name, addr, err)
			return
		}
		r.o.Logf("airband: %s server for %s on %s (read-only)", name, dev, ln.Addr())
		r.goroutine(func() {
			if err := serveFn(ctx, ln); err != nil {
				r.o.Logf("airband: %s server stopped: %v", name, err)
			}
		})
	}
	run("rtl_tcp", s.RTLTCP, (&serve.RTLTCP{Hub: r.hub, Device: dev, Allow: allow, MaxClients: s.MaxClients, ReadOnly: true}).Serve)
	run("spyserver", s.SpyServer, (&serve.SpyServer{Hub: r.hub, Device: dev, Allow: allow, MaxClients: s.MaxClients}).Serve)
}

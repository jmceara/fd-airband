package engine

import (
	"context"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-sdr/driver"
	"github.com/jmceara/fd-sdr/driver/remote"
)

// stagedDev is a remote receiver with fixed stages (like a SpyServer): it does not take the default rate,
// offers its own rate and a smaller one, and its server limits the band it shows.
type stagedDev struct {
	*synthDev
	span int
}

func (d *stagedDev) Capabilities() driver.Capabilities {
	c := d.synthDev.Capabilities()
	c.SampleRates = []int{d.rate, d.rate / 2}
	c.MaxSpanHz = d.span
	return c
}

func TestIsRemote(t *testing.T) {
	for d, want := range map[config.Device]bool{
		{Driver: "rtltcp"}: true, {Driver: "spyserver"}: true, {Driver: "sdrpp"}: true,
		{Driver: "soapy", URL: "soapy://remote=h"}: true, {Driver: "soapy", URL: "soapy:driver=hackrf"}: false,
		{Driver: "rtlsdr"}: false, {Driver: "iqfile", URL: "x.cu8"}: false,
	} {
		if IsRemote(d) != want {
			t.Errorf("%+v: want %v", d, want)
		}
	}
}

// A remote receiver that does not offer the default rate streams the stage that covers it best, reports its
// span and its link, and the planner gets that span; a local dongle has no link judgement.
func TestEngine_RemoteReceiverStageSpanAndLink(t *testing.T) {
	checkGoroutines(t)
	spy := &stagedDev{synthDev: newSynth("spy", testRate, 2048), span: 200_000}
	local := newSynth("loc", testRate, 2048)
	opener := OpenerFunc(func(_ context.Context, c config.Device) (driver.Device, error) {
		if c.ID == "spy" {
			return spy, nil
		}
		return local, nil
	})
	e, k := newEngine(t, Options{Opener: opener, Lossless: true, QueueBlocks: 4})
	cfg := baseConfig(testRate, "loc")
	cfg.Devices = append(cfg.Devices, config.Device{ID: "spy", Driver: "spyserver", URL: "spyserver://h", Enabled: true, Gain: "auto"})
	cfg.Channels = []config.Channel{channel("a", 118_000_000), channel("b", 118_090_000), channel("c", 127_000_000)}
	if err := e.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	k.waitFor(t, "both running", func() bool {
		return devMetrics(e, "spy").State == StateRunning && devMetrics(e, "loc").State == StateRunning
	})
	m := devMetrics(e, "spy")
	if m.SampleRate != testRate || m.Caps == nil || !m.Caps.Remote || m.Caps.MaxSpanHz != 200_000 || m.Link == nil {
		t.Fatalf("remote metrics %+v caps %+v", m, m.Caps)
	}
	if l := devMetrics(e, "loc"); l.Link != nil || l.Caps == nil || l.Caps.Remote {
		t.Fatalf("local metrics %+v", l)
	}
	if spy.setErrs.Load() == 0 {
		t.Fatal("the default rate was never asked for")
	}
	p := e.Plan()
	for _, dp := range p.Devices {
		if dp.Device == "spy" && dp.SpanHz != 200_000 {
			t.Fatalf("the planner did not get the remote span: %+v", p.Devices)
		}
	}
}

func TestLinkWatch_LostBlocksMakeItSlowOnce(t *testing.T) {
	var calls int
	w := newLinkWatch(func(remote.LinkState) { calls++ })
	pool := driver.NewPool(4096)
	t0 := time.Unix(100, 0)
	// 2048 cu8 samples every ms = 2.048 MS/s, but one block in ten is missing (sequence gap).
	var seq uint64
	for i := 0; i < 25_000; i++ {
		b := pool.Get()
		b.Format, b.Rate = driver.FormatCU8, 0
		seq++
		if i%10 == 0 {
			seq++
		}
		b.Seq = seq
		w.observe(b, t0.Add(time.Duration(i)*time.Millisecond), 2_048_000)
		b.Release()
	}
	st := w.state()
	if !st.Ready || !st.Slow || st.Lost == 0 || calls != 1 {
		t.Fatalf("state %+v, %d calls", st, calls)
	}
}

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-sdr/plotkit"
)

// Spectrum frame constants (the frame and the pacing are the plot kit's).
const (
	SpectrumVersion   = plotkit.FrameVersion
	SpectrumKind      = plotkit.FrameKind
	SpectrumHeaderLen = plotkit.HeaderLen

	DefaultSpectrumWidth = plotkit.DefaultWidth
	MinSpectrumWidth     = plotkit.MinWidth
	MaxSpectrumWidth     = plotkit.MaxWidth
	DefaultSpectrumFPS   = plotkit.DefaultFPS
)

// wsSpectrum streams one dongle's spectrum: ws/spectrum?device&width&fps.
// The engine computes it only while a client watches (lease). Per client:
// its own rate (fps), its own width (bins are max-pooled down, never
// interpolated up) and stride degradation — when sending a frame takes more
// than half the frame interval the client is sent every 2nd, 4th … 8th frame,
// and the stride halves again after about 2 s of fast sends. The client may
// send {"fps":n,"width":n} at any time.
func (h *Handler) wsSpectrum(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	devs := h.o.Config.Current().Devices
	dev := q.Get("device")
	if dev == "" && len(devs) == 1 {
		dev = devs[0].ID
	}
	idx := -1
	for i, d := range devs {
		if d.ID == dev {
			idx = i
		}
	}
	var p plotkit.Params
	p.Width, _ = strconv.Atoi(q.Get("width"))
	p.FPS, _ = strconv.Atoi(q.Get("fps"))
	p.Clamp(engine.MaxSpectrumFPS)
	watch, err := h.o.Engine.WatchSpectrum(dev, p.FPS)
	if errors.Is(err, engine.ErrUnknownDevice) || idx < 0 {
		if watch != nil {
			watch.Close()
		}
		writeError(w, http.StatusNotFound, "unknown_device", "no configured device "+strconv.Quote(dev))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "spectrum_failed", err.Error())
		return
	}
	h.serveWS(w, r, func(ws *wsConn) error {
		defer func() { watch.Close() }()
		var (
			buf   []byte
			pacer plotkit.Pacer
		)
		for {
			select {
			case <-ws.ctx.Done():
				return nil
			case <-ws.ping.C:
				if err := ws.sendPing(); err != nil {
					return err
				}
			case msg := <-ws.in:
				np := p
				if json.Unmarshal(msg, &np) != nil {
					continue
				}
				np.Clamp(engine.MaxSpectrumFPS)
				if np.FPS != p.FPS {
					nw, err := h.o.Engine.WatchSpectrum(dev, np.FPS)
					if err != nil {
						return err
					}
					watch.Close()
					watch = nw
					pacer.Reset()
				}
				p = np
			case f := <-watch.C():
				if !pacer.Take() {
					continue
				}
				buf = encodeSpectrum(buf[:0], &f, uint16(idx), p.Width)
				t0 := time.Now()
				if err := ws.write(websocket.BinaryMessage, buf); err != nil {
					return err
				}
				pacer.Sent(time.Since(t0), p.FPS)
			}
		}
	})
}

// encodeSpectrum appends the binary spectrum frame of f with at most width bins.
func encodeSpectrum(dst []byte, f *engine.SpectrumFrame, devIdx uint16, width int) []byte {
	return plotkit.AppendFrame(dst, plotkit.Frame{Seq: uint32(f.Seq), CentreHz: f.CentreHz, SpanHz: f.SpanHz, NoiseDB: f.NoiseDB, Bins: f.Bins}, devIdx, width)
}

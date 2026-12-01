package api

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"git.jonis.com.br/jmaurin/fd-airband/engine"
	"git.jonis.com.br/jmaurin/fd-sdr/dsp/spectrum"
)

// Spectrum frame constants.
const (
	SpectrumVersion   = 1
	SpectrumKind      = 1
	SpectrumHeaderLen = 40

	DefaultSpectrumWidth = 1024
	MinSpectrumWidth     = 64
	MaxSpectrumWidth     = 8192
	DefaultSpectrumFPS   = 10

	// maxStride bounds the degradation: a slow client gets at worst every
	// maxStride-th frame of the rate it asked for.
	maxStride = 8
)

// spectrumParams is the query (and the JSON a client may send to change it).
type spectrumParams struct {
	Width int `json:"width"`
	FPS   int `json:"fps"`
}

func (p *spectrumParams) clamp() {
	if p.Width <= 0 {
		p.Width = DefaultSpectrumWidth
	}
	p.Width = min(max(p.Width, MinSpectrumWidth), MaxSpectrumWidth)
	if p.FPS <= 0 {
		p.FPS = DefaultSpectrumFPS
	}
	p.FPS = min(max(p.FPS, 1), engine.MaxSpectrumFPS)
}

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
	var p spectrumParams
	p.Width, _ = strconv.Atoi(q.Get("width"))
	p.FPS, _ = strconv.Atoi(q.Get("fps"))
	p.clamp()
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
			buf                []byte
			stride, skip, fast = 1, 0, 0
			interval           = time.Second / time.Duration(p.FPS)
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
				np.clamp()
				if np.FPS != p.FPS {
					nw, err := h.o.Engine.WatchSpectrum(dev, np.FPS)
					if err != nil {
						return err
					}
					watch.Close()
					watch, interval, stride, skip, fast = nw, time.Second/time.Duration(np.FPS), 1, 0, 0
				}
				p = np
			case f := <-watch.C():
				if skip++; skip < stride {
					continue
				}
				skip = 0
				buf = encodeSpectrum(buf[:0], &f, uint16(idx), p.Width)
				t0 := time.Now()
				if err := ws.write(websocket.BinaryMessage, buf); err != nil {
					return err
				}
				switch d := time.Since(t0); {
				case d > interval/2:
					stride, fast = min(stride*2, maxStride), 0
				case d < interval/8 && stride > 1:
					if fast++; fast >= 2*p.FPS/stride {
						stride, fast = stride/2, 0
					}
				}
			}
		}
	})
}

// encodeSpectrum appends the binary spectrum frame of f with at most width bins.
func encodeSpectrum(dst []byte, f *engine.SpectrumFrame, devIdx uint16, width int) []byte {
	n := len(f.Bins)
	out := n
	if width < n {
		out = width
	}
	var hdr [SpectrumHeaderLen]byte
	hdr[0], hdr[1] = SpectrumVersion, SpectrumKind
	binary.LittleEndian.PutUint16(hdr[2:], devIdx)
	binary.LittleEndian.PutUint32(hdr[4:], uint32(f.Seq))
	binary.LittleEndian.PutUint64(hdr[8:], math.Float64bits(f.CentreHz))
	binary.LittleEndian.PutUint64(hdr[16:], math.Float64bits(f.SpanHz))
	binary.LittleEndian.PutUint32(hdr[24:], uint32(out))
	binary.LittleEndian.PutUint32(hdr[28:], math.Float32bits(spectrum.FloorDB))
	binary.LittleEndian.PutUint32(hdr[32:], math.Float32bits(spectrum.StepDB))
	binary.LittleEndian.PutUint32(hdr[36:], math.Float32bits(f.NoiseDB))
	dst = append(dst, hdr[:]...)
	if out == n {
		return append(dst, f.Bins...)
	}
	// Max-pool: output bin j covers input bins [j·n/out, (j+1)·n/out), so a
	// narrow carrier never disappears when the view is narrower.
	for j := range out {
		lo, hi := j*n/out, (j+1)*n/out
		m := f.Bins[lo]
		for _, v := range f.Bins[lo+1 : max(hi, lo+1)] {
			m = max(m, v)
		}
		dst = append(dst, m)
	}
	return dst
}

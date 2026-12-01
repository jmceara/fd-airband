//go:build windows

package output

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// newSoundcard plays on the machine's own audio output through the Windows
// waveOut API (winmm.dll), called with syscall — no cgo. Device "default"
// (or empty) is the wave mapper; a number picks that waveOut device.
func newSoundcard(c config.Output, o StreamOptions) (Output, error) {
	if c.Soundcard == nil {
		return nil, errors.New("soundcard settings missing")
	}
	id := uint32(waveMapper)
	if d := c.Soundcard.Device; d != "" && d != "default" {
		n, err := strconv.ParseUint(d, 10, 32)
		if err != nil {
			return nil, fmt.Errorf(`soundcard device must be "default" or a waveOut device number, got %q`, d)
		}
		id = uint32(n)
	}
	op := sinkOpener{
		check: func() error { return procWaveOutOpen.Find() },
		open: func(_ context.Context, rate, ch int) (pcmSink, error) {
			return openWaveOut(id, rate, ch)
		},
	}
	return newStream(c, o, op, false), nil
}

var (
	winmm                            = syscall.NewLazyDLL("winmm.dll")
	procWaveOutOpen                  = winmm.NewProc("waveOutOpen")
	procWaveOutClose                 = winmm.NewProc("waveOutClose")
	procWaveOutPrepareHeader         = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutUnprepareHdr          = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutWrite                 = winmm.NewProc("waveOutWrite")
	procWaveOutReset                 = winmm.NewProc("waveOutReset")
	procWaveOutGetNumDevs            = winmm.NewProc("waveOutGetNumDevs")
	errWaveOutStalled                = errors.New("waveOut: the device stopped consuming audio")
	waveBuffers                      = 16
	waveStallTimeout                 = 2 * time.Second
	wavePoll                         = 5 * time.Millisecond
	waveMapper               uintptr = 0xFFFFFFFF
)

const (
	waveFormatPCM = 1
	whdrDone      = 0x00000001
	whdrPrepared  = 0x00000002
	callbackNull  = 0
)

// waveFormatEx is WAVEFORMATEX (18 bytes; Go pads the tail, cbSize = 0).
type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	CbSize         uint16
}

// waveHdr is WAVEHDR; natural Go alignment matches the C layout.
type waveHdr struct {
	Data          *byte
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32 // written by the driver: read atomically
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

type waveBuf struct {
	hdr      waveHdr
	data     []byte
	prepared bool
}

// waveOut is a sink on an open waveOut device: a ring of buffers handed to
// the driver; Write waits (polling WHDR_DONE, CALLBACK_NULL) for the oldest
// one to be played before reusing it. Buffers and headers are pinned while
// the driver may touch them.
type waveOut struct {
	h      uintptr
	label  string
	bufs   []*waveBuf
	next   int
	pin    runtime.Pinner
	mu     sync.Mutex
	closed atomic.Bool
}

func waveCall(p *syscall.LazyProc, args ...uintptr) error {
	r, _, _ := p.Call(args...)
	if r != 0 {
		return fmt.Errorf("%s: MMRESULT %d", p.Name, r)
	}
	return nil
}

func openWaveOut(id uint32, rate, ch int) (*waveOut, error) {
	if err := procWaveOutOpen.Find(); err != nil {
		return nil, err
	}
	n, _, _ := procWaveOutGetNumDevs.Call()
	if n == 0 {
		return nil, errors.New("waveOut: no audio output device")
	}
	wf := waveFormatEx{FormatTag: waveFormatPCM, Channels: uint16(ch), SamplesPerSec: uint32(rate),
		AvgBytesPerSec: uint32(rate * ch * 2), BlockAlign: uint16(ch * 2), BitsPerSample: 16}
	w := &waveOut{label: fmt.Sprintf("waveOut device %s", deviceLabel(id))}
	dev := uintptr(id)
	if id == uint32(waveMapper) {
		dev = waveMapper
	}
	if err := waveCall(procWaveOutOpen, uintptr(unsafe.Pointer(&w.h)), dev, uintptr(unsafe.Pointer(&wf)),
		0, 0, callbackNull); err != nil {
		return nil, err
	}
	for range waveBuffers {
		b := &waveBuf{}
		w.pin.Pin(b)
		w.bufs = append(w.bufs, b)
	}
	return w, nil
}

func deviceLabel(id uint32) string {
	if id == uint32(waveMapper) {
		return "default"
	}
	return strconv.FormatUint(uint64(id), 10)
}

func (w *waveOut) Write(p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return errors.New("waveOut closed")
	}
	b := w.bufs[w.next]
	if b.prepared {
		deadline := time.Now().Add(waveStallTimeout)
		for atomic.LoadUint32(&b.hdr.Flags)&whdrDone == 0 {
			if time.Now().After(deadline) {
				return errWaveOutStalled
			}
			time.Sleep(wavePoll)
		}
		if err := w.unprepare(b); err != nil {
			return err
		}
	}
	if cap(b.data) < len(p) {
		b.data = make([]byte, len(p))
		w.pin.Pin(&b.data[0])
	}
	b.data = b.data[:len(p)]
	copy(b.data, p)
	b.hdr = waveHdr{Data: &b.data[0], BufferLength: uint32(len(p))}
	size := unsafe.Sizeof(b.hdr)
	if err := waveCall(procWaveOutPrepareHeader, w.h, uintptr(unsafe.Pointer(&b.hdr)), size); err != nil {
		return err
	}
	b.prepared = true
	if err := waveCall(procWaveOutWrite, w.h, uintptr(unsafe.Pointer(&b.hdr)), size); err != nil {
		return err
	}
	w.next = (w.next + 1) % len(w.bufs)
	return nil
}

func (w *waveOut) unprepare(b *waveBuf) error {
	b.prepared = false
	return waveCall(procWaveOutUnprepareHdr, w.h, uintptr(unsafe.Pointer(&b.hdr)), unsafe.Sizeof(b.hdr))
}

// Close stops playback (waveOutReset returns every buffer), releases the
// buffers and the device. Safe to call while a Write waits: the reset marks
// the buffers done.
func (w *waveOut) Close() error {
	if w.closed.Swap(true) {
		return nil
	}
	procWaveOutReset.Call(w.h)
	w.mu.Lock()
	defer w.mu.Unlock()
	procWaveOutReset.Call(w.h) // again: a Write that was waiting may have queued one more
	for _, b := range w.bufs {
		if b.prepared {
			w.unprepare(b)
		}
	}
	err := waveCall(procWaveOutClose, w.h)
	w.pin.Unpin()
	return err
}

func (w *waveOut) Note() string { return w.label }

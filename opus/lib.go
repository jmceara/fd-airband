// Package opus encodes Opus (RFC 6716) with libopus loaded at run time and
// frames it in Ogg (RFC 3533, RFC 7845), for the Icecast output and the .ogg
// recordings. libopus is BSD-3-Clause; it is never linked: the
// binary stays CGO_ENABLED=0 and finds the library like the SDR libraries
// (git.jonis.com.br/jmaurin/fd-sdr/driver/native). Only plain C calls are made
// (opus_encoder_create/ctl/encode/destroy, opus_get_version_string).
package opus

import (
	"errors"
	"fmt"
	"runtime"
	"sync"

	"git.jonis.com.br/jmaurin/fd-sdr/driver/native"
)

// ErrUnavailable is returned (wrapped, with the reason) when libopus cannot be loaded.
var ErrUnavailable = errors.New("libopus not found")

var spec = native.Spec{
	Name: "libopus",
	Files: native.Names{
		Linux:   []string{"libopus.so.0", "libopus.so"},
		Windows: []string{"opus.dll", "libopus-0.dll"},
		Darwin:  []string{"libopus.0.dylib", "libopus.dylib"},
	},
	Hint: "install libopus (Debian/Raspberry Pi OS: sudo apt install libopus0; macOS: brew install opus; " +
		"Windows: opus.dll next to the program or in %LOCALAPPDATA%/FD/native)",
}

type funcs struct {
	create, ctl, encode, destroy, version uintptr
}

var (
	loadOnce sync.Once
	fn       funcs
	loadErr  error
	libPath  string
)

// unavailable keeps the loader's message (it already names libopus and what
// was tried) and matches ErrUnavailable.
type unavailable struct{ err error }

func (u unavailable) Error() string   { return u.err.Error() }
func (u unavailable) Unwrap() []error { return []error{ErrUnavailable, u.err} }

func load() error {
	loadOnce.Do(func() {
		l, err := native.Open(spec, "")
		if err != nil {
			loadErr = unavailable{err}
			return
		}
		if err := l.Bind([]native.Sym{
			{Name: "opus_encoder_create", Fn: &fn.create},
			{Name: "opus_encoder_ctl", Fn: &fn.ctl},
			{Name: "opus_encode", Fn: &fn.encode},
			{Name: "opus_encoder_destroy", Fn: &fn.destroy},
			{Name: "opus_get_version_string", Fn: &fn.version, Optional: true},
		}); err != nil {
			loadErr = unavailable{err}
			return
		}
		libPath = l.Path
	})
	return loadErr
}

// Available loads libopus once and reports why it cannot be used (nil = ready).
func Available() error { return load() }

// Version is libopus's version string ("libopus 1.3.1"), or "" when not loaded.
func Version() string {
	if load() != nil || fn.version == 0 {
		return ""
	}
	return native.GoString(native.Call(fn.version), 64)
}

// Path is what was loaded (an absolute path or a bare system name).
func Path() string {
	if load() != nil {
		return ""
	}
	return libPath
}

// libopus constants (opus_defines.h).
const (
	appVoIP       = 2048
	ctlSetBitrate = 4002
	okCode        = 0
)

// Encoder is one libopus encoder. Not safe for concurrent use.
type Encoder struct {
	st       uintptr
	rate, ch int
	frame    int // samples per channel in one 20 ms frame
	pcm      []int16
	out      []byte
	errOut   *int32
}

// FrameDuration is the length of every packet the Encoder makes.
const FrameDuration = 20 // ms

// SupportedRate reports whether Opus takes rate as its input rate.
func SupportedRate(rate int) bool {
	switch rate {
	case 8000, 12000, 16000, 24000, 48000:
		return true
	}
	return false
}

// NewEncoder returns a VoIP encoder for rate (8/12/16/24/48 kHz) and 1 or 2
// channels; kbps > 0 sets the bitrate (0 = libopus's own choice).
func NewEncoder(rate, channels, kbps int) (*Encoder, error) {
	if err := load(); err != nil {
		return nil, err
	}
	if !SupportedRate(rate) || channels < 1 || channels > 2 {
		return nil, fmt.Errorf("opus: unsupported format %d Hz × %d", rate, channels)
	}
	e := &Encoder{rate: rate, ch: channels, frame: rate * FrameDuration / 1000, errOut: native.Out(new(int32))}
	e.pcm = make([]int16, 0, e.frame*channels)
	e.out = make([]byte, 4000)
	st := native.Call(fn.create, uintptr(rate), uintptr(channels), appVoIP, uintptr(ptrOf(e.errOut)))
	runtime.KeepAlive(e.errOut)
	if st == 0 || *e.errOut != okCode {
		return nil, fmt.Errorf("opus_encoder_create: error %d", *e.errOut)
	}
	e.st = st
	if kbps > 0 && ctlSafe {
		// opus_encoder_ctl is variadic: only called where variadic integer
		// arguments travel like fixed ones (not darwin/arm64).
		if r := int32(native.Call(fn.ctl, st, ctlSetBitrate, uintptr(kbps*1000))); r != okCode {
			e.Close()
			return nil, fmt.Errorf("opus: set bitrate %d kbit/s: error %d", kbps, r)
		}
	}
	return e, nil
}

// FrameSamples is the number of samples per channel in one packet.
func (e *Encoder) FrameSamples() int { return e.frame }

// Encode encodes exactly one frame of interleaved PCM16 and returns the
// packet (valid until the next call).
func (e *Encoder) Encode(pcm []int16) ([]byte, error) {
	if e.st == 0 {
		return nil, errors.New("opus: encoder closed")
	}
	if len(pcm) != e.frame*e.ch {
		return nil, fmt.Errorf("opus: frame of %d samples, want %d", len(pcm), e.frame*e.ch)
	}
	n := int32(native.Call(fn.encode, e.st, uintptr(ptrOf(&pcm[0])), uintptr(e.frame),
		uintptr(ptrOf(&e.out[0])), uintptr(len(e.out))))
	runtime.KeepAlive(pcm)
	runtime.KeepAlive(e.out)
	if n < 0 {
		return nil, fmt.Errorf("opus_encode: error %d", n)
	}
	return e.out[:n], nil
}

// Close frees the encoder.
func (e *Encoder) Close() {
	if e.st != 0 {
		native.Call(fn.destroy, e.st)
		e.st = 0
	}
}

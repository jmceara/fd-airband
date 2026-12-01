// Package demod turns one channel of complex baseband (~16 kS/s from the
// channelizer) into audio: AM envelope, synchronous AM (PLL), NFM, and the
// Chain that runs the whole voice path (channel filter, squelch,
// demodulator, DC removal, AGC, 300–3000 Hz band-pass, enhancements,
// resampling to 8/16 kHz) plus offset-carrier (climax) detection.
//
// Every Process method writes into caller buffers and does not allocate.
package demod

import (
	"errors"

	"git.jonis.com.br/jmaurin/fd-sdr/dsp/simd"
)

// ErrInvalidParameter is returned by constructors given a value outside its range.
var ErrInvalidParameter = errors.New("demod: invalid parameter")

// Envelope is the AM envelope detector: y = |x| (exact square root, SIMD).
// The output carries the carrier as DC; the chain's DC blocker removes it.
type Envelope struct{}

// Process writes |src[i]| into dst and returns min(len(dst), len(src)).
func (Envelope) Process(dst []float32, src []complex64) int {
	n := min(len(dst), len(src))
	simd.Magnitude(dst[:n], src[:n])
	return n
}

// Reset is a no-op (the detector has no state).
func (Envelope) Reset() {}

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

	"github.com/jmceara/fd-sdr/dsp"
)

// ErrInvalidParameter is returned by constructors given a value outside its range.
var ErrInvalidParameter = errors.New("demod: invalid parameter")

// Envelope is the AM envelope detector, shared with the other receivers
// through fd-sdr (y = |x|, exact square root, SIMD).
type Envelope = dsp.Envelope

package opus

import (
	"io"
	"math/rand/v2"
)

// Stream turns PCM16 into an Ogg Opus byte stream on w: it cuts the samples
// into 20 ms frames, encodes them and pages them. Not safe for concurrent use.
type Stream struct {
	enc     *Encoder
	ogg     *OggWriter
	pending []int16
	samples int64 // per channel, accepted
	ch      int
	up      int // 48 kHz samples per frame

	w       io.Writer
	rate    int
	perPage int
	vendor  string
	chained int64 // bytes of the logical streams already ended
}

// NewStream starts an Ogg Opus stream of rate/channels at kbps (0 = libopus
// default) on w, perPage packets per Ogg page (1 s of audio = 50 packets).
func NewStream(w io.Writer, rate, channels, kbps, perPage int) (*Stream, error) {
	enc, err := NewEncoder(rate, channels, kbps)
	if err != nil {
		return nil, err
	}
	vendor := Version()
	if vendor == "" {
		vendor = "libopus"
	}
	ogg, err := NewOggWriter(w, rand.Uint32(), rate, channels, perPage, vendor)
	if err != nil {
		enc.Close()
		return nil, err
	}
	return &Stream{enc: enc, ogg: ogg, ch: channels, up: 48000 * FrameDuration / 1000,
		w: w, rate: rate, perPage: perPage, vendor: vendor,
		pending: make([]int16, 0, enc.FrameSamples()*channels)}, nil
}

// Write encodes interleaved PCM16; a partial frame waits for the next call.
func (s *Stream) Write(pcm []int16) error {
	s.samples += int64(len(pcm) / s.ch)
	full := cap(s.pending)
	for len(pcm) > 0 {
		k := min(full-len(s.pending), len(pcm))
		s.pending = append(s.pending, pcm[:k]...)
		pcm = pcm[k:]
		if len(s.pending) < full {
			return nil
		}
		pkt, err := s.enc.Encode(s.pending)
		if err != nil {
			return err
		}
		s.pending = s.pending[:0]
		if err := s.ogg.WritePacket(pkt, s.up); err != nil {
			return err
		}
	}
	return nil
}

// Retitle ends the current logical stream and chains a new one whose OpusTags
// carry TITLE=title: the way to change the metadata of a live Ogg stream.
// The encoder and a partial frame carry over.
func (s *Stream) Retitle(title string) error {
	if err := s.ogg.Close(); err != nil {
		return err
	}
	next, err := NewOggWriter(s.w, rand.Uint32(), s.rate, s.ch, s.perPage, s.vendor, "TITLE="+title)
	if err != nil {
		return err
	}
	s.chained += s.ogg.Bytes()
	s.ogg = next
	return nil
}

// Flush pages the packets encoded so far (a live stream calls it each chunk).
func (s *Stream) Flush() error { return s.ogg.Flush() }

// Close pads the last frame with silence, writes the end of stream and frees
// the encoder. It does not close w.
func (s *Stream) Close() error {
	var err error
	if len(s.pending) > 0 {
		pad := make([]int16, cap(s.pending)-len(s.pending))
		n := s.samples
		err = s.Write(pad)
		s.samples = n
	}
	if cerr := s.ogg.Close(); err == nil {
		err = cerr
	}
	s.enc.Close()
	return err
}

// Samples is the number of samples per channel written.
func (s *Stream) Samples() int64 { return s.samples }

// Bytes is the size of the Ogg stream written so far.
func (s *Stream) Bytes() int64 { return s.chained + s.ogg.Bytes() }

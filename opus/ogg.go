package opus

import (
	"encoding/binary"
	"errors"
	"io"
)

// Ogg page framing (RFC 3533) of an Opus stream (RFC 7845): page 0 carries
// OpusHead alone (beginning of stream), page 1 OpusTags, then the audio
// packets, several per page; the last page has the end-of-stream flag. The
// granule position counts 48 kHz samples including the pre-skip.

const (
	flagContinued = 0x01
	flagBOS       = 0x02
	flagEOS       = 0x04

	maxSegments = 255
	// PreSkip is the decoder delay written to OpusHead, in 48 kHz samples
	// (libopus's look-ahead at the VoIP setting; RFC 7845 §4.2 advises 80 ms
	// of pre-roll, a player that trusts pre-skip only trims these samples).
	PreSkip = 312
)

var crcTable = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return
}()

// oggCRC is the page checksum: CRC-32, polynomial 0x04c11db7, initial value
// 0, no reflection, no final xor (RFC 3533 §6).
func oggCRC(b []byte) uint32 {
	var c uint32
	for _, v := range b {
		c = c<<8 ^ crcTable[byte(c>>24)^v]
	}
	return c
}

// OggWriter writes Opus packets as Ogg pages to w.
type OggWriter struct {
	w        io.Writer
	serial   uint32
	seq      uint32
	granule  int64 // of the last packet added
	segs     []byte
	body     []byte
	packets  int
	perPage  int
	bytes    int64
	err      error
	finished bool
}

// NewOggWriter writes the two header pages and returns a writer that puts at
// most perPage packets on a page (a page is also flushed by Flush). rate is
// the original input rate stored in OpusHead.
func NewOggWriter(w io.Writer, serial uint32, rate, channels, perPage int, vendor string, comments ...string) (*OggWriter, error) {
	o := &OggWriter{w: w, serial: serial, perPage: max(perPage, 1), granule: 0}
	head := make([]byte, 0, 19)
	head = append(head, "OpusHead"...)
	head = append(head, 1, byte(channels))
	head = binary.LittleEndian.AppendUint16(head, PreSkip)
	head = binary.LittleEndian.AppendUint32(head, uint32(rate))
	head = binary.LittleEndian.AppendUint16(head, 0) // output gain
	head = append(head, 0)                           // mapping family 0: mono/stereo
	o.add(head)
	if err := o.page(flagBOS, 0); err != nil {
		return nil, err
	}
	tags := append([]byte("OpusTags"), binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))...)
	tags = append(tags, vendor...)
	tags = binary.LittleEndian.AppendUint32(tags, uint32(len(comments))) // "NAME=value" user comments
	for _, c := range comments {
		tags = binary.LittleEndian.AppendUint32(tags, uint32(len(c)))
		tags = append(tags, c...)
	}
	o.add(tags)
	if err := o.page(0, 0); err != nil {
		return nil, err
	}
	o.granule = PreSkip
	return o, nil
}

// add appends one packet's lacing and data to the pending page.
func (o *OggWriter) add(p []byte) {
	n := len(p)
	for n >= 255 {
		o.segs = append(o.segs, 255)
		n -= 255
	}
	o.segs = append(o.segs, byte(n))
	o.body = append(o.body, p...)
	o.packets++
}

func lacing(n int) int { return n/255 + 1 }

// WritePacket adds one packet of samples48k samples (at 48 kHz).
func (o *OggWriter) WritePacket(p []byte, samples48k int) error {
	if o.err != nil {
		return o.err
	}
	if o.finished {
		return errors.New("ogg: stream finished")
	}
	if lacing(len(p)) > maxSegments {
		return errors.New("ogg: packet too large")
	}
	if len(o.segs)+lacing(len(p)) > maxSegments {
		if err := o.page(0, o.granule); err != nil {
			return err
		}
	}
	o.add(p)
	o.granule += int64(samples48k)
	if o.packets >= o.perPage {
		return o.page(0, o.granule)
	}
	return nil
}

// Flush writes the pending packets as a page now.
func (o *OggWriter) Flush() error {
	if o.err != nil || o.packets == 0 {
		return o.err
	}
	return o.page(0, o.granule)
}

// Close writes the last page with the end-of-stream flag.
func (o *OggWriter) Close() error {
	if o.finished {
		return o.err
	}
	o.finished = true
	if o.err != nil {
		return o.err
	}
	return o.page(flagEOS, o.granule)
}

// Bytes is what has been written so far.
func (o *OggWriter) Bytes() int64 { return o.bytes }

// Granule is the granule position of the last packet added (48 kHz samples,
// pre-skip included).
func (o *OggWriter) Granule() int64 { return o.granule }

func (o *OggWriter) page(flags byte, granule int64) error {
	h := make([]byte, 27, 27+len(o.segs)+len(o.body))
	copy(h, "OggS")
	h[4] = 0
	h[5] = flags
	binary.LittleEndian.PutUint64(h[6:], uint64(granule))
	binary.LittleEndian.PutUint32(h[14:], o.serial)
	binary.LittleEndian.PutUint32(h[18:], o.seq)
	h[26] = byte(len(o.segs))
	h = append(h, o.segs...)
	h = append(h, o.body...)
	binary.LittleEndian.PutUint32(h[22:], oggCRC(h))
	o.seq++
	o.segs, o.body, o.packets = o.segs[:0], o.body[:0], 0
	n, err := o.w.Write(h)
	o.bytes += int64(n)
	if err != nil {
		o.err = err
	}
	return err
}

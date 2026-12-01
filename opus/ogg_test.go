package opus

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// crcBitwise is the page CRC computed bit by bit (RFC 3533 §6), independent
// of the table in oggCRC.
func crcBitwise(b []byte) uint32 {
	var c uint32
	for _, v := range b {
		c ^= uint32(v) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
	}
	return c
}

type page struct {
	flags   byte
	granule int64
	serial  uint32
	seq     uint32
	segs    []byte
	body    []byte
}

// parsePages splits an Ogg stream and checks every page's CRC.
func parsePages(t *testing.T, b []byte) []page {
	t.Helper()
	var out []page
	for len(b) > 0 {
		if len(b) < 27 || string(b[:4]) != "OggS" || b[4] != 0 {
			t.Fatalf("bad page header at %d bytes from the end", len(b))
		}
		n := int(b[26])
		segs := b[27 : 27+n]
		size := 0
		for _, s := range segs {
			size += int(s)
		}
		total := 27 + n + size
		raw := append([]byte(nil), b[:total]...)
		want := binary.LittleEndian.Uint32(raw[22:])
		binary.LittleEndian.PutUint32(raw[22:], 0)
		if got := crcBitwise(raw); got != want {
			t.Fatalf("page %d: crc %08x, computed %08x", len(out), want, got)
		}
		out = append(out, page{flags: b[5], granule: int64(binary.LittleEndian.Uint64(b[6:])),
			serial: binary.LittleEndian.Uint32(b[14:]), seq: binary.LittleEndian.Uint32(b[18:]),
			segs: segs, body: b[27+n : total]})
		b = b[total:]
	}
	return out
}

func TestOggCRC_KnownValue(t *testing.T) {
	// "OggS" alone, worked by hand with the bitwise form; the table must agree
	// on every byte value.
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	if oggCRC(all) != crcBitwise(all) || oggCRC([]byte("OggS")) != crcBitwise([]byte("OggS")) {
		t.Fatal("table CRC differs from the bitwise CRC")
	}
	if oggCRC(nil) != 0 {
		t.Fatal("CRC of nothing must be 0 (initial value 0, no final xor)")
	}
}

// The header pages, lacing of a 600-byte packet (255, 255, 90), the packets
// per page, the granule positions and the end-of-stream page, byte for byte.
func TestOggWriter_Pages(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewOggWriter(&buf, 0x01020304, 16000, 1, 3, "test")
	if err != nil {
		t.Fatal(err)
	}
	sizes := []int{10, 600, 0, 20, 30}
	for i, n := range sizes {
		if err := w.WritePacket(bytes.Repeat([]byte{byte(i + 1)}, n), 960); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	pg := parsePages(t, buf.Bytes())
	if len(pg) != 4 {
		t.Fatalf("%d pages, want head, tags, 3 packets, 2 packets + EOS", len(pg))
	}
	head := pg[0].body
	if pg[0].flags != flagBOS || pg[0].granule != 0 || len(pg[0].segs) != 1 || string(head[:8]) != "OpusHead" ||
		head[8] != 1 || head[9] != 1 || binary.LittleEndian.Uint16(head[10:]) != PreSkip ||
		binary.LittleEndian.Uint32(head[12:]) != 16000 || len(head) != 19 {
		t.Fatalf("OpusHead page %+v", pg[0])
	}
	tags := pg[1].body
	if pg[1].flags != 0 || pg[1].granule != 0 || string(tags[:8]) != "OpusTags" ||
		binary.LittleEndian.Uint32(tags[8:]) != 4 || string(tags[12:16]) != "test" || len(tags) != 20 {
		t.Fatalf("OpusTags page %q", tags)
	}
	if !bytes.Equal(pg[2].segs, []byte{10, 255, 255, 90, 0}) || len(pg[2].body) != 610 ||
		pg[2].granule != PreSkip+3*960 || pg[2].flags != 0 {
		t.Fatalf("audio page 1: segs %v granule %d", pg[2].segs, pg[2].granule)
	}
	if !bytes.Equal(pg[3].segs, []byte{20, 30}) || pg[3].flags != flagEOS || pg[3].granule != PreSkip+5*960 {
		t.Fatalf("last page: segs %v flags %x granule %d", pg[3].segs, pg[3].flags, pg[3].granule)
	}
	for i, p := range pg {
		if p.serial != 0x01020304 || p.seq != uint32(i) {
			t.Fatalf("page %d serial %x seq %d", i, p.serial, p.seq)
		}
	}
	if w.Bytes() != int64(buf.Len()) {
		t.Fatalf("Bytes %d, wrote %d", w.Bytes(), buf.Len())
	}
}

// A page never holds more than 255 lacing values.
func TestOggWriter_SplitsAtSegmentLimit(t *testing.T) {
	var buf bytes.Buffer
	w, _ := NewOggWriter(&buf, 1, 8000, 1, 1000, "")
	for range 100 {
		if err := w.WritePacket(make([]byte, 300), 960); err != nil { // 2 lacing values each
			t.Fatal(err)
		}
	}
	w.Close()
	for i, p := range parsePages(t, buf.Bytes()) {
		if len(p.segs) > 255 {
			t.Fatalf("page %d has %d segments", i, len(p.segs))
		}
	}
}

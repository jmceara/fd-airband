package audio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
)

// ToPCM16 appends src (float, full scale ±1) to dst as 16-bit PCM, clipped.
func ToPCM16(dst []int16, src []float32) []int16 {
	for _, v := range src {
		s := math.Round(float64(v) * 32767)
		dst = append(dst, int16(min(max(s, -32768), 32767)))
	}
	return dst
}

// WAVHeaderLen is the size of the canonical PCM header WAVWriter writes.
const WAVHeaderLen = 44

// maxWAVData is the largest data chunk a RIFF size field can describe.
const maxWAVData = math.MaxUint32 - WAVHeaderLen

// ErrWAVFull means the file reached the 4 GiB RIFF limit.
var ErrWAVFull = errors.New("audio: WAV file reached the 4 GiB RIFF limit")

// WAVWriter writes a mono 16-bit PCM WAV file. The header is written with
// zero sizes first and patched by Close, so an interrupted file still has a
// valid header layout (players read it up to the end of the data). Not safe
// for concurrent use.
type WAVWriter struct {
	f    *os.File
	w    *bufio.Writer
	rate int
	n    int64 // data bytes
	buf  []byte
}

// CreateWAV creates path exclusively (an existing file is an error, never
// overwritten) and writes the header.
func CreateWAV(path string, rate int) (*WAVWriter, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	w := &WAVWriter{f: f, w: bufio.NewWriterSize(f, 32<<10), rate: rate}
	if _, err := w.w.Write(wavHeader(rate, 0)); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	return w, nil
}

// Rate is the sample rate of the file.
func (w *WAVWriter) Rate() int { return w.rate }

// DataBytes is the PCM data written so far.
func (w *WAVWriter) DataBytes() int64 { return w.n }

// Samples is the number of samples written so far.
func (w *WAVWriter) Samples() int64 { return w.n / 2 }

// WriteFloat appends float samples (±1 full scale) as PCM16.
func (w *WAVWriter) WriteFloat(s []float32) error {
	if w.n+int64(2*len(s)) > maxWAVData {
		return ErrWAVFull
	}
	b := w.buf[:0]
	for _, v := range s {
		x := math.Round(float64(v) * 32767)
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(min(max(x, -32768), 32767))))
	}
	w.buf = b
	n, err := w.w.Write(b)
	w.n += int64(n)
	return err
}

// Close flushes, patches the RIFF and data sizes and closes the file.
func (w *WAVWriter) Close() error {
	err := w.w.Flush()
	if err == nil {
		_, err = w.f.WriteAt(wavHeader(w.rate, w.n), 0)
	}
	if cerr := w.f.Close(); err == nil {
		err = cerr
	}
	return err
}

func wavHeader(rate int, data int64) []byte {
	h := make([]byte, 0, WAVHeaderLen)
	h = append(h, "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(36+data))
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 16)             // fmt chunk size
	h = binary.LittleEndian.AppendUint16(h, 1)              // PCM
	h = binary.LittleEndian.AppendUint16(h, 1)              // mono
	h = binary.LittleEndian.AppendUint32(h, uint32(rate))   // sample rate
	h = binary.LittleEndian.AppendUint32(h, uint32(rate*2)) // byte rate
	h = binary.LittleEndian.AppendUint16(h, 2)              // block align
	h = binary.LittleEndian.AppendUint16(h, 16)             // bits per sample
	h = append(h, "data"...)
	return binary.LittleEndian.AppendUint32(h, uint32(data))
}

// ReadWAV reads a file WAVWriter wrote (mono PCM16, canonical header):
// sample rate and samples. For tests and tools, not a general WAV parser.
func ReadWAV(r io.Reader) (rate int, pcm []int16, err error) {
	h := make([]byte, WAVHeaderLen)
	if _, err = io.ReadFull(r, h); err != nil {
		return 0, nil, err
	}
	if string(h[0:4]) != "RIFF" || string(h[8:16]) != "WAVEfmt " || string(h[36:40]) != "data" ||
		binary.LittleEndian.Uint16(h[20:]) != 1 || binary.LittleEndian.Uint16(h[22:]) != 1 ||
		binary.LittleEndian.Uint16(h[34:]) != 16 {
		return 0, nil, errors.New("audio: not a mono PCM16 WAV written by WAVWriter")
	}
	rate = int(binary.LittleEndian.Uint32(h[24:]))
	n := binary.LittleEndian.Uint32(h[40:])
	data := make([]byte, n)
	if _, err = io.ReadFull(r, data); err != nil {
		return rate, nil, err
	}
	pcm = make([]int16, n/2)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(data[2*i:]))
	}
	return rate, pcm, nil
}

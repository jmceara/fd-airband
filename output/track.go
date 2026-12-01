package output

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"

	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/opus"
)

// File formats of a "file" output.
const (
	FormatWAV  = "wav"  // default
	FormatOpus = "opus" // Ogg Opus, libopus in process
	FormatMP3  = "mp3"  // external ffmpeg (LAME is LGPL: run, never linked)
)

// track is one recording file being written, whatever its format.
type track interface {
	Rate() int
	Samples() int64   // per channel
	FileBytes() int64 // size of the file so far (MP3: the PCM handed over until closed)
	WriteFloat(s []float32) error
	Close() error
}

// formatExt is the file extension of a format.
func formatExt(f string) string {
	switch f {
	case FormatOpus:
		return ".ogg"
	case FormatMP3:
		return ".mp3"
	}
	return ".wav"
}

// wavTrack is the plain WAV writer.
type wavTrack struct{ *audio.WAVWriter }

func (w wavTrack) FileBytes() int64 { return w.DataBytes() + audio.WAVHeaderLen }

// opusTrack writes Ogg Opus to a file.
type opusTrack struct {
	f    *os.File
	st   *opus.Stream
	rate int
	pcm  []int16
}

// opusFilePerPage: 50 packets = 1 s per Ogg page in a file.
const opusFilePerPage = 50

func createOpus(path string, rate int) (track, error) {
	if !opus.SupportedRate(rate) {
		return nil, fmt.Errorf("opus recording: audio rate %d Hz is not an Opus rate (8000/16000)", rate)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := opus.NewStream(f, rate, 1, 0, opusFilePerPage)
	if err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	return &opusTrack{f: f, st: st, rate: rate}, nil
}

func (t *opusTrack) Rate() int        { return t.rate }
func (t *opusTrack) Samples() int64   { return t.st.Samples() }
func (t *opusTrack) FileBytes() int64 { return t.st.Bytes() }
func (t *opusTrack) WriteFloat(s []float32) error {
	t.pcm = audio.ToPCM16(t.pcm[:0], s)
	return t.st.Write(t.pcm)
}
func (t *opusTrack) Close() error {
	err := t.st.Close()
	if cerr := t.f.Close(); err == nil {
		err = cerr
	}
	return err
}

// mp3Track pipes PCM16 into an ffmpeg that writes the MP3 file.
type mp3Track struct {
	p       *procSink
	path    string
	rate    int
	samples int64
	size    int64
	pcm     []int16
	buf     []byte
}

// mp3FileKbps is the MP3 bitrate of recordings (mono voice).
const mp3FileKbps = 32

func createMP3(ctx context.Context, ffmpeg, path string, rate int) (track, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // claim the name like the others
	if err != nil {
		return nil, err
	}
	f.Close()
	p, err := startProc(ctx, "ffmpeg mp3 → "+path, ffmpeg, mp3Args(mp3FileKbps, rate, 1, path), nil)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return &mp3Track{p: p, path: path, rate: rate}, nil
}

func (t *mp3Track) Rate() int        { return t.rate }
func (t *mp3Track) Samples() int64   { return t.samples }
func (t *mp3Track) FileBytes() int64 { return t.size }
func (t *mp3Track) WriteFloat(s []float32) error {
	t.pcm = audio.ToPCM16(t.pcm[:0], s)
	t.buf = t.buf[:0]
	for _, v := range t.pcm {
		t.buf = binary.LittleEndian.AppendUint16(t.buf, uint16(v))
	}
	t.samples += int64(len(s))
	t.size += int64(len(t.buf)) * mp3FileKbps * 1000 / 8 / int64(2*t.rate) // estimate until closed
	return t.p.Write(t.buf)
}
func (t *mp3Track) Close() error {
	t.p.Close() // ffmpeg flushes and exits when stdin ends
	fi, err := os.Stat(t.path)
	if err != nil {
		return err
	}
	t.size = fi.Size()
	return nil
}

//go:build unix

package output

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// newSoundcard plays on the machine's own audio output: Linux through aplay
// (alsa-utils), macOS through ffplay.
func newSoundcard(c config.Output, o StreamOptions) (Output, error) {
	if c.Soundcard == nil {
		return nil, errors.New("soundcard settings missing")
	}
	dev := c.Soundcard.Device
	var prog string
	var args func(rate, ch int) []string
	switch runtime.GOOS {
	case "linux":
		prog, args = o.Aplay, func(rate, ch int) []string { return aplayArgs(dev, rate, ch) }
	case "darwin":
		prog, args = o.FFplay, func(rate, ch int) []string { return ffplayArgs(rate, ch) }
	default:
		return nil, fmt.Errorf("soundcard output is not supported on %s", runtime.GOOS)
	}
	op := sinkOpener{
		check: func() error { return lookProgram(prog, "the soundcard output plays through it") },
		open: func(ctx context.Context, rate, ch int) (pcmSink, error) {
			return startProc(ctx, prog+" "+soundName(dev), prog, args(rate, ch), nil)
		},
	}
	return newStream(c, o, op, false), nil
}

func aplayArgs(dev string, rate, ch int) []string {
	args := []string{"-q", "-t", "raw", "-f", "S16_LE", "-r", strconv.Itoa(rate), "-c", strconv.Itoa(ch)}
	if dev != "" && dev != "default" {
		args = append(args, "-D", dev)
	}
	return args
}

// ffplayArgs: ffplay plays on the system default output (the device setting
// is not used on macOS). The raw-PCM demuxer options are named as AVOptions
// (sample_rate, ch_layout — FFmpeg ≥ 5.1), which ffplay accepts.
func ffplayArgs(rate, ch int) []string {
	layout := "mono"
	if ch == 2 {
		layout = "stereo"
	}
	return []string{"-hide_banner", "-loglevel", "error", "-nodisp", "-f", "s16le",
		"-sample_rate", strconv.Itoa(rate), "-ch_layout", layout, "-i", "pipe:0"}
}

func soundName(dev string) string {
	if dev == "" {
		return "default"
	}
	return dev
}

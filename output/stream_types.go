package output

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// DefaultIcecastKbps is the MP3 bitrate when the output does not set one
// (Opus without a bitrate takes libopus's own choice for voice).
const DefaultIcecastKbps = 32

func itoa(n int) string { return strconv.Itoa(n) }

// newPipe writes PCM16 into the stdin of the operator's command, run through
// the shell with AIRBAND_RATE, AIRBAND_CHANNELS and AIRBAND_FORMAT=s16le.
func newPipe(c config.Output, o StreamOptions) (Output, error) {
	if c.Pipe == nil || c.Pipe.Command == "" {
		return nil, errors.New("pipe command missing")
	}
	line := c.Pipe.Command
	op := sinkOpener{open: func(ctx context.Context, rate, ch int) (pcmSink, error) {
		return startShell(ctx, "pipe", line, []string{"AIRBAND_RATE=" + strconv.Itoa(rate),
			"AIRBAND_CHANNELS=" + strconv.Itoa(ch), "AIRBAND_FORMAT=s16le"})
	}}
	return newStream(c, o, op, false), nil
}

// udpDatagram bounds one datagram (well under a 1500-byte MTU; a multiple of
// 4 so a stereo PCM16 frame is never split).
const udpDatagram = 1280

// newUDP sends raw PCM16 datagrams to host:port, only while a source is heard.
func newUDP(c config.Output, o StreamOptions) (Output, error) {
	if c.UDP == nil || c.UDP.Addr == "" {
		return nil, errors.New("udp address missing")
	}
	addr := c.UDP.Addr
	op := sinkOpener{
		check: func() error {
			_, err := net.ResolveUDPAddr("udp", addr)
			return err
		},
		open: func(ctx context.Context, _, _ int) (pcmSink, error) {
			var d net.Dialer
			conn, err := d.DialContext(ctx, "udp", addr)
			if err != nil {
				return nil, err
			}
			return &udpSink{conn: conn, addr: addr}, nil
		},
	}
	return newStream(c, o, op, true), nil
}

// udpSink never fails on a send error: nobody listening (ICMP port
// unreachable) is normal for a UDP feed; errors are counted in the note.
type udpSink struct {
	conn   net.Conn
	addr   string
	errors atomic.Uint64
	closed atomic.Bool
}

func (u *udpSink) Write(b []byte) error {
	for len(b) > 0 {
		n := min(len(b), udpDatagram)
		if _, err := u.conn.Write(b[:n]); err != nil {
			if u.closed.Load() {
				return err
			}
			u.errors.Add(1)
		}
		b = b[n:]
	}
	return nil
}

func (u *udpSink) Close() error {
	if u.closed.Swap(true) {
		return nil
	}
	return u.conn.Close()
}

func (u *udpSink) Note() string {
	if n := u.errors.Load(); n > 0 {
		return fmt.Sprintf("udp → %s (%d send errors)", u.addr, n)
	}
	return "udp → " + u.addr
}

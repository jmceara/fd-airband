package output

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/opus"
)

// Native Icecast source client: an HTTP PUT to the mount with Basic
// auth and Expect: 100-continue, then the encoded stream as the request body
// (no Content-Length, no chunking, as libshout does with Icecast 2.4+). The
// password only travels in that header, never in a command line.

const (
	icecastDialTimeout  = 10 * time.Second
	icecastWriteTimeout = 10 * time.Second // a stalled server fails the output (the router backs off and retries)
)

// Values of icecast.format.
const (
	IcecastFormatOpus = "opus" // default: Ogg Opus by libopus, in process
	IcecastFormatMP3  = "mp3"  // MP3 by an external ffmpeg (LAME is LGPL: run, never linked)
)

// icecastEndpoint is a parsed icecast.url.
type icecastEndpoint struct {
	host  string // host:port
	mount string
	tls   bool
	user  string
	pass  string
}

func (e icecastEndpoint) where() string { return e.host + e.mount }

func parseIcecast(ic config.IcecastOut) (icecastEndpoint, error) {
	u, err := url.Parse(ic.URL)
	if err != nil {
		return icecastEndpoint{}, fmt.Errorf("icecast url: %w", err)
	}
	e := icecastEndpoint{mount: u.Path, user: ic.User, pass: string(ic.Password)}
	port := "80"
	switch u.Scheme {
	case "http", "icecast":
	case "https":
		e.tls, port = true, "443"
	default:
		return e, fmt.Errorf("icecast url: scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" || u.Path == "" || u.Path == "/" {
		return e, errors.New("icecast url: needs a host and a mount point (http://host:8000/mount)")
	}
	e.host = u.Host
	if u.Port() == "" {
		e.host = net.JoinHostPort(u.Hostname(), port)
	}
	if e.user == "" {
		e.user = "source"
	}
	return e, nil
}

// dialIcecast opens a source connection; the server's refusal (wrong
// password, mount in use) is the error.
func dialIcecast(ctx context.Context, e icecastEndpoint, contentType, name string) (net.Conn, error) {
	d := net.Dialer{Timeout: icecastDialTimeout}
	var conn net.Conn
	var err error
	if e.tls {
		host, _, _ := net.SplitHostPort(e.host)
		conn, err = (&tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: host}}).DialContext(ctx, "tcp", e.host)
	} else {
		conn, err = d.DialContext(ctx, "tcp", e.host)
	}
	if err != nil {
		return nil, fmt.Errorf("icecast %s: %w", e.where(), err)
	}
	auth := base64.StdEncoding.EncodeToString([]byte(e.user + ":" + e.pass))
	req := "PUT " + e.mount + " HTTP/1.1\r\n" +
		"Host: " + e.host + "\r\n" +
		"Authorization: Basic " + auth + "\r\n" +
		"User-Agent: fd-airband\r\n" +
		"Content-Type: " + contentType + "\r\n" +
		"Ice-Name: " + headerSafe(name) + "\r\n" +
		"Ice-Public: 0\r\n" +
		"Expect: 100-continue\r\n\r\n"
	conn.SetDeadline(time.Now().Add(icecastDialTimeout))
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, fmt.Errorf("icecast %s: %w", e.where(), err)
	}
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("icecast %s: no answer: %w", e.where(), err)
	}
	for { // skip the response headers
		h, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("icecast %s: %w", e.where(), err)
		}
		if strings.TrimSpace(h) == "" {
			break
		}
	}
	f := strings.Fields(line)
	if len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/") || (f[1] != "100" && f[1] != "200") {
		conn.Close()
		msg := strings.TrimSpace(line)
		if len(f) >= 2 && f[1] == "401" {
			msg += " (wrong user or password)"
		}
		return nil, fmt.Errorf("icecast %s refused the source: %s", e.where(), msg)
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}

func headerSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// deadlineConn bounds every write.
type deadlineConn struct{ net.Conn }

func (c deadlineConn) Write(b []byte) (int, error) {
	c.SetWriteDeadline(time.Now().Add(icecastWriteTimeout))
	return c.Conn.Write(b)
}

// opusIcecastSink encodes the PCM16 stream to Ogg Opus straight onto the
// source connection.
type opusIcecastSink struct {
	*icecastMonitor
	mu    sync.Mutex
	conn  net.Conn
	st    *opus.Stream
	pcm   []int16
	note  string
	close sync.Once
}

func (s *opusIcecastSink) Write(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pcm = pcm16(s.pcm[:0], b)
	return s.st.Write(s.pcm)
}

// SetTitle chains a new Ogg stream carrying the title: Icecast refuses URL
// metadata updates on Ogg mounts.
func (s *opusIcecastSink) SetTitle(title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Retitle(headerSafe(title))
}

// pcm16 decodes little-endian PCM16 bytes.
func pcm16(dst []int16, b []byte) []int16 {
	for i := 0; i+1 < len(b); i += 2 {
		dst = append(dst, int16(binary.LittleEndian.Uint16(b[i:])))
	}
	return dst
}

func (s *opusIcecastSink) Close() error {
	var err error
	s.close.Do(func() {
		s.icecastMonitor.stop()
		s.conn.Close() // unblocks a write stuck on a stalled server first
		s.mu.Lock()
		err = s.st.Close()
		s.mu.Unlock()
	})
	return err
}

func (s *opusIcecastSink) Note() string { return s.note }

// opusPerPage is the Ogg page size of the live stream: 10 packets = 200 ms
// (a 28-byte page header per 200 ms instead of per 20 ms packet).
const opusPerPage = 10

// newIcecast streams the output to an Icecast mount: Ogg Opus encoded in
// process (default) or MP3 by an external ffmpeg whose stdout goes through
// the same native source connection.
func newIcecast(c config.Output, o StreamOptions) (Output, error) {
	if c.Icecast == nil {
		return nil, errors.New("icecast settings missing")
	}
	ep, err := parseIcecast(*c.Icecast)
	if err != nil {
		return nil, err
	}
	kbps := c.Icecast.BitrateKbps
	name := c.Label
	if name == "" {
		name = c.ID
	}
	var op sinkOpener
	switch c.Icecast.Format {
	case "", IcecastFormatOpus:
		op = sinkOpener{
			check: func() error {
				if err := opus.Available(); err != nil {
					return fmt.Errorf("icecast (opus): %w", err)
				}
				return nil
			},
			open: func(ctx context.Context, rate, ch int) (pcmSink, error) {
				if !opus.SupportedRate(rate) {
					return nil, fmt.Errorf("icecast (opus): audio rate %d Hz is not an Opus rate (8000/16000)", rate)
				}
				conn, err := dialIcecast(ctx, ep, "audio/ogg", name)
				if err != nil {
					return nil, err
				}
				st, err := opus.NewStream(deadlineConn{conn}, rate, ch, kbps, opusPerPage)
				if err != nil {
					conn.Close()
					return nil, err
				}
				note := fmt.Sprintf("icecast → %s (opus)", ep.where())
				if kbps > 0 {
					note = fmt.Sprintf("icecast → %s (opus %d kbit/s)", ep.where(), kbps)
				}
				return &opusIcecastSink{icecastMonitor: startIcecastMonitor(ctx, ep), conn: conn, st: st, note: note}, nil
			},
		}
	case IcecastFormatMP3:
		if kbps <= 0 {
			kbps = DefaultIcecastKbps
		}
		op = sinkOpener{
			check: func() error { return lookProgram(o.FFmpeg, "the icecast mp3 format encodes with an external ffmpeg") },
			open: func(ctx context.Context, rate, ch int) (pcmSink, error) {
				conn, err := dialIcecast(ctx, ep, "audio/mpeg", name)
				if err != nil {
					return nil, err
				}
				p, err := startProcOut(ctx, "ffmpeg mp3 → icecast "+ep.where(), o.FFmpeg,
					mp3Args(kbps, rate, ch, "pipe:1"), nil, deadlineConn{conn})
				if err != nil {
					conn.Close()
					return nil, err
				}
				return &mp3IcecastSink{connProc: &connProc{procSink: p, conn: conn}, icecastMonitor: startIcecastMonitor(ctx, ep), ep: ep, ctx: ctx, logf: o.Logf}, nil
			},
		}
	default:
		return nil, fmt.Errorf("icecast format %q: must be opus or mp3", c.Icecast.Format)
	}
	st := newStream(c, o, op, false)
	st.tags = c.Icecast.SendTags
	return st, nil
}

// connProc is an encoder process whose stdout is the source connection.
type connProc struct {
	*procSink
	conn net.Conn
}

func (c *connProc) Close() error {
	err := c.procSink.Close()
	c.conn.Close()
	return err
}

// mp3Args encodes s16le from stdin to MP3 at out (a file or pipe:1). Nothing
// secret is ever an argument.
func mp3Args(kbps, rate, ch int, out string) []string {
	return []string{"-hide_banner", "-loglevel", "error",
		"-f", "s16le", "-ar", itoa(rate), "-ac", itoa(ch), "-i", "pipe:0",
		"-c:a", "libmp3lame", "-b:a", itoa(kbps) + "k", "-f", "mp3", "-y", out}
}

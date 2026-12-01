package output

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// icecastStatusEvery is how often the listener count is read.
const icecastStatusEvery = 10 * time.Second

var icecastHTTP = &http.Client{Timeout: 5 * time.Second}

func (e icecastEndpoint) base() string {
	if e.tls {
		return "https://" + e.host
	}
	return "http://" + e.host
}

// icecastMonitor reads the listener count of a mount from the server's public
// status page while the source is connected.
type icecastMonitor struct {
	n      atomic.Int64 // -1 = unknown
	cancel context.CancelFunc
}

func startIcecastMonitor(ctx context.Context, e icecastEndpoint) *icecastMonitor {
	ctx, cancel := context.WithCancel(ctx)
	m := &icecastMonitor{cancel: cancel}
	m.n.Store(-1)
	go func() {
		defer func() { _ = recover() }()
		t := time.NewTicker(icecastStatusEvery)
		defer t.Stop()
		first := time.After(2 * time.Second) // the mount shows up shortly after connecting
		for {
			select {
			case <-ctx.Done():
				return
			case <-first:
			case <-t.C:
			}
			if n, err := fetchListeners(ctx, e); err == nil {
				m.n.Store(int64(n))
			} else {
				m.n.Store(-1)
			}
		}
	}()
	return m
}

func (m *icecastMonitor) stop() { m.cancel() }

// Listeners reports the last count read; known is false until the server answered.
func (m *icecastMonitor) Listeners() (int, bool) {
	n := m.n.Load()
	return int(max(n, 0)), n >= 0
}

func fetchListeners(ctx context.Context, e icecastEndpoint) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base()+"/status-json.xsl", nil)
	if err != nil {
		return 0, err
	}
	res, err := icecastHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("icecast status: %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, err
	}
	return parseListeners(body, e.mount)
}

// parseListeners finds mount in status-json.xsl. "source" is an object with
// one mount and an array with several.
func parseListeners(body []byte, mount string) (int, error) {
	var doc struct {
		Icestats struct {
			Source json.RawMessage `json:"source"`
		} `json:"icestats"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, fmt.Errorf("icecast status: %w", err)
	}
	type source struct {
		ListenURL string `json:"listenurl"`
		Listeners int    `json:"listeners"`
	}
	var list []source
	if json.Unmarshal(doc.Icestats.Source, &list) != nil {
		var one source
		if err := json.Unmarshal(doc.Icestats.Source, &one); err != nil {
			return 0, fmt.Errorf("icecast status: %w", err)
		}
		list = []source{one}
	}
	for _, s := range list {
		// the host in listenurl is the server's own idea of its name
		if u, err := url.Parse(s.ListenURL); err == nil && strings.EqualFold(u.Path, mount) {
			return s.Listeners, nil
		}
	}
	return 0, fmt.Errorf("icecast status: mount %s not listed", mount)
}

// mp3IcecastSink is the ffmpeg → Icecast sink. MP3 titles are set through the
// server's metadata URL.
type mp3IcecastSink struct {
	*connProc
	*icecastMonitor
	ep   icecastEndpoint
	ctx  context.Context
	logf func(format string, args ...any)
	busy sync.Mutex // one update at a time, in order
}

// SetTitle never blocks or fails the audio: a refused update is only logged.
func (s *mp3IcecastSink) SetTitle(title string) error {
	go func() {
		defer func() { _ = recover() }()
		s.busy.Lock()
		defer s.busy.Unlock()
		if err := updateTitle(s.ctx, s.ep, title); err != nil && s.logf != nil {
			s.logf("airband: icecast %s title: %v", s.ep.where(), err)
		}
	}()
	return nil
}

func (s *mp3IcecastSink) Close() error {
	s.icecastMonitor.stop()
	return s.connProc.Close()
}

func updateTitle(ctx context.Context, e icecastEndpoint, title string) error {
	q := url.Values{"mode": {"updinfo"}, "mount": {e.mount}, "charset": {"UTF-8"}, "song": {title}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base()+"/admin/metadata?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(e.user, e.pass)
	res, err := icecastHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("metadata update refused: %s", res.Status)
	}
	return nil
}

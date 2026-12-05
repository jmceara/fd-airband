package api

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The background player's stream: an endless WAV that flows with nobody
// talking, and whose channels can be changed while it runs.
func TestLiveStream_EndlessWAVAndUpdate(t *testing.T) {
	r := newRig(t, rigOpts{iq: writeIQ(t)})
	base := r.srv.URL + Prefix + "live/stream"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	do := func(method, u, body string) *http.Response {
		req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}

	if res := do("GET", base+"?sid=x", ""); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad request: %d", res.StatusCode)
	}
	if res := do("POST", base+"/unknown-stream", `{"sub":[]}`); res.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown stream: %d", res.StatusCode)
	}

	res := do("GET", base+"?sid=abcdefgh&s="+url.QueryEscape(`{"sub":[{"id":"twr","gain":1}]}`), "")
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "audio/wav" {
		t.Fatalf("stream: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	head := make([]byte, 44+6400)
	if _, err := io.ReadFull(res.Body, head); err != nil {
		t.Fatal(err)
	}
	if string(head[:4]) != "RIFF" || string(head[36:40]) != "data" {
		t.Fatalf("not a WAV header: %q", head[:44])
	}
	if up := do("POST", base+"/abcdefgh", `{"sub":[],"duck":12}`); up.StatusCode != http.StatusNoContent {
		t.Fatalf("update: %d", up.StatusCode)
	}
	if _, err := io.ReadFull(res.Body, head[:3200]); err != nil {
		t.Fatal(err)
	}
}

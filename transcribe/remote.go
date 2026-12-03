package transcribe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Remote is a client of a whisper.cpp server (whisper-server) or of any
// endpoint that takes the same multipart form: POST <url>/inference with
// file, prompt, language, temperature and response_format=verbose_json.
type Remote struct {
	// URL is the server ("http://host:8080"); a URL with a path other than "/" is used as given.
	URL string
	// HTTP is the client (nil = one with Timeout).
	HTTP *http.Client
	// Timeout bounds one request (default 2 minutes).
	Timeout time.Duration
	// Name labels the results ("remote" by default; Local uses "local").
	Name string
	// Model labels the results (optional).
	Model string
	// Now is the clock for ProcMs (tests); default time.Now.
	Now func() time.Time
	// MinCtx is the smallest audio context (encoder frames, 50 a second) a clip is sent with: a clip shorter than
	// MinCtx/50 s is encoded as MinCtx frames instead of Whisper's whole 30 s window (1500), which cuts the encoder's
	// cost. 0 = DefaultMinCtx; 1500 or more = always the whole window. Much below 768 the text degrades (measured).
	MinCtx int
	// Retries is how many times a request that failed for the server's sake (connection refused or reset, timeout,
	// HTTP 5xx/429) is sent again, after RetryDelay, then 3×RetryDelay, … (default 2; < 0 = never).
	Retries int
	// RetryDelay is the first wait before a retry (default 1 s).
	RetryDelay time.Duration
}

// DefaultMinCtx is the default MinCtx: 768 frames (15.4 s).
const DefaultMinCtx = 768

// maxClipBytes bounds the uploaded file: 10 minutes of 16 kHz mono PCM16.
const maxClipBytes = 20 << 20

// endpoint is the inference URL.
func (r *Remote) endpoint() (string, error) {
	u, err := url.Parse(strings.TrimSpace(r.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: bad server address %q", ErrUnavailable, r.URL)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/inference"
	}
	return u.String(), nil
}

// Transcribe uploads the clip and parses the verbose_json answer, retrying what failed for the server's sake.
func (r *Remote) Transcribe(ctx context.Context, c Clip) (Result, error) {
	retries, delay := r.Retries, r.RetryDelay
	if retries == 0 {
		retries = 2
	}
	if delay <= 0 {
		delay = time.Second
	}
	for attempt := 0; ; attempt++ {
		res, err := r.once(ctx, c)
		if err == nil || !errors.Is(err, ErrUnavailable) || attempt >= retries || ctx.Err() != nil {
			return res, err
		}
		if _, bad := r.endpoint(); bad != nil {
			return res, err // a malformed address never gets better
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return res, err
		case <-t.C:
		}
		delay *= 3
	}
}

// once is one request.
func (r *Remote) once(ctx context.Context, c Clip) (Result, error) {
	ep, err := r.endpoint()
	if err != nil {
		return Result{}, err
	}
	minCtx := r.MinCtx
	if minCtx <= 0 {
		minCtx = DefaultMinCtx
	}
	body, ctype, err := clipForm(c, minCtx)
	if err != nil {
		return Result{}, err
	}
	now := r.Now
	if now == nil {
		now = time.Now
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, body)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", ctype)
	cl := r.HTTP
	if cl == nil {
		cl = &http.Client{Timeout: timeout}
	}
	t0 := now()
	resp, err := cl.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			return Result{}, fmt.Errorf("%w: HTTP %d %s", ErrUnavailable, resp.StatusCode, msg)
		}
		return Result{}, fmt.Errorf("%w: HTTP %d %s", ErrClip, resp.StatusCode, msg)
	}
	res, err := parseVerbose(raw)
	if err != nil {
		return Result{}, err
	}
	res.ProcMs = now().Sub(t0).Milliseconds()
	res.Engine = r.Name
	if res.Engine == "" {
		res.Engine = "remote"
	}
	res.Model = r.Model
	return res, nil
}

// clipForm builds the multipart body with the audio context that covers a WAV clip (at least minCtx frames; none
// when that reaches the whole window).
func clipForm(c Clip, minCtx int) (*bytes.Buffer, string, error) {
	f, err := os.Open(c.Path)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrClip, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() > maxClipBytes || st.Size() < 44 {
		return nil, "", fmt.Errorf("%w: %s: size", ErrClip, filepath.Base(c.Path))
	}
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	fw, err := w.CreateFormFile("file", filepath.Base(c.Path))
	if err != nil {
		return nil, "", err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrClip, err)
	}
	lang := c.Language
	if lang == "" {
		lang = "auto"
	}
	fields := [][2]string{{"response_format", "verbose_json"}, {"temperature", "0.0"}, {"language", lang}}
	if minCtx < 1500 {
		if d, ok := wavDuration(f); ok {
			if n := audioCtx(d, minCtx); n < 1500 {
				fields = append(fields, [2]string{"audio_ctx", strconv.Itoa(n)})
			}
		}
	}
	if c.Prompt != "" {
		fields = append(fields, [2]string{"prompt", c.Prompt})
	}
	for _, kv := range fields {
		if err := w.WriteField(kv[0], kv[1]); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &b, w.FormDataContentType(), nil
}

// verbose is the part of whisper-server's verbose_json we read.
type verbose struct {
	Text     string  `json:"text"`
	Language string  `json:"language"`
	Duration float64 `json:"duration"`
	Error    string  `json:"error"`
	Segments []struct {
		Text       string  `json:"text"`
		AvgLogprob float64 `json:"avg_logprob"`
	} `json:"segments"`
}

// parseVerbose reads the answer; confidence = exp of the mean token log-probability, segments weighted by their
// text length.
func parseVerbose(raw []byte) (Result, error) {
	var v verbose
	if err := json.Unmarshal(raw, &v); err != nil {
		return Result{}, fmt.Errorf("%w: answer is not JSON: %v", ErrUnavailable, err)
	}
	if v.Error != "" {
		return Result{}, fmt.Errorf("%w: %s", ErrClip, v.Error)
	}
	res := Result{Text: strings.Join(strings.Fields(v.Text), " "), Language: v.Language, AudioMs: int64(v.Duration * 1000)}
	var sum, w float64
	for _, s := range v.Segments {
		n := float64(len(strings.TrimSpace(s.Text)))
		if n == 0 || math.IsNaN(s.AvgLogprob) || math.IsInf(s.AvgLogprob, 0) {
			continue
		}
		sum += s.AvgLogprob * n
		w += n
	}
	if w > 0 {
		res.Confidence = math.Round(math.Exp(sum/w)*1000) / 1000
	}
	return res, nil
}

// audioCtx is the Whisper encoder context that covers d: the encoder sees 50 frames a second (1500 for its 30 s
// window), plus a margin of 64 frames (1.3 s), at least minCtx: with too little context the decoder runs out of
// audio and repeats or invents words.
func audioCtx(d time.Duration, minCtx int) int {
	n := int(math.Ceil(d.Seconds()*50)) + 64
	return min(1500, max(minCtx, n))
}

// wavDuration reads the length of a PCM WAV from its header (fmt byte rate and data size), whatever the chunk order.
func wavDuration(f io.ReaderAt) (time.Duration, bool) {
	var h [12]byte
	if _, err := f.ReadAt(h[:], 0); err != nil || string(h[0:4]) != "RIFF" || string(h[8:12]) != "WAVE" {
		return 0, false
	}
	off := int64(12)
	var byteRate, dataSize uint32
	for i := 0; i < 32 && (byteRate == 0 || dataSize == 0); i++ {
		var ch [8]byte
		if _, err := f.ReadAt(ch[:], off); err != nil {
			break
		}
		size := uint32(ch[4]) | uint32(ch[5])<<8 | uint32(ch[6])<<16 | uint32(ch[7])<<24
		switch string(ch[0:4]) {
		case "fmt ":
			var fm [16]byte
			if _, err := f.ReadAt(fm[:], off+8); err != nil {
				return 0, false
			}
			byteRate = uint32(fm[8]) | uint32(fm[9])<<8 | uint32(fm[10])<<16 | uint32(fm[11])<<24
		case "data":
			dataSize = size
		}
		off += 8 + int64(size) + int64(size&1)
	}
	if byteRate == 0 || dataSize == 0 || dataSize == 0xFFFFFFFF {
		return 0, false
	}
	return time.Duration(float64(dataSize) / float64(byteRate) * float64(time.Second)), true
}

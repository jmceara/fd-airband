// Package transcribe turns recorded transmissions into text with Whisper.
//
// The engine is whisper.cpp's HTTP server (whisper-server), always a separate
// process, never linked: Local starts and supervises one on this machine (at
// the lowest CPU and I/O priority, with the threads the receiver leaves free);
// Remote talks to one that runs elsewhere. Service is the part the receiver
// owns: a bounded queue of clips, one worker, a CPU budget that pauses the
// work whenever reception needs the processor (a dropped block, or the whole
// CPU above 85 %), a prompt with the channel's vocabulary and the callsigns of
// the aircraft that were near, and the result stored with the transmission.
package transcribe

import (
	"context"
	"errors"
)

// Clip is one recording to transcribe.
type Clip struct {
	ID       int64  // activity row
	Channel  string // channel id
	Path     string // WAV file
	Prompt   string // initial prompt (vocabulary, callsigns)
	Language string // "auto", "en", "pt", …
}

// Result is the text of a clip.
type Result struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"` // 0..1: exp of the mean token log-probability
	Language   string  `json:"language,omitempty"`
	ProcMs     int64   `json:"proc_ms"`         // processing time
	AudioMs    int64   `json:"audio_ms"`        // clip length as the engine saw it
	Engine     string  `json:"engine"`          // "local" or "remote"
	Model      string  `json:"model,omitempty"` // model name or file
}

// RTF is the real-time factor of the result: processing time / audio length (below 1 = faster than real time).
func (r Result) RTF() float64 {
	if r.AudioMs <= 0 {
		return 0
	}
	return float64(r.ProcMs) / float64(r.AudioMs)
}

// Engine transcribes one clip. Implementations are safe for use by one worker at a time.
type Engine interface {
	Transcribe(ctx context.Context, c Clip) (Result, error)
}

// Errors.
var (
	// ErrUnavailable: the engine cannot run (no binary, no model, server not answering); the clip stays queued.
	ErrUnavailable = errors.New("transcribe: engine unavailable")
	// ErrClip: this clip cannot be transcribed (unreadable, unsupported format); it is dropped.
	ErrClip = errors.New("transcribe: clip rejected")
)

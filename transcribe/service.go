package transcribe

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// Store is the part of the activity log the service uses.
type Store interface {
	Get(ctx context.Context, id int64) (activity.Entry, error)
	SetTranscript(ctx context.Context, id int64, t activity.Transcript) error
}

// ServiceOptions configures NewService.
type ServiceOptions struct {
	Store  Store                 // required
	Config func() *config.Config // required: the current configuration
	Budget *Budget               // nil = never paused, one thread
	// DataDir resolves relative recording paths and holds whisper/ (binary and models may live there).
	DataDir string
	// QueueMax bounds the queue (default 64).
	QueueMax int
	Logf     func(format string, args ...any)
	Now      func() time.Time
	// NewEngine builds the engine of a configuration (tests); default Local or Remote from the mode.
	NewEngine func(t config.Transcription, f Found, threads int) Engine
	// OnTranscript is told about every transcript stored (the keyword alerts); it runs on the worker goroutine
	// and should return quickly. Nil = nobody.
	OnTranscript func(e activity.Entry, t activity.Transcript)
	// Detect finds the binary and the model (tests); default Detect.
	Detect func(binary, model, dataDir string) Found
}

// Service queues recorded transmissions and transcribes them one at a time within the CPU budget.
type Service struct {
	o     ServiceOptions
	queue *Queue
	wake  chan struct{}

	mu      sync.Mutex
	cfg     config.Transcription
	eng     Engine
	found   Found
	threads int
	st      Status
}

// Status is what GET status shows of the transcription.
type Status struct {
	Mode        string  `json:"mode"`             // off, local, remote, auto
	Engine      string  `json:"engine,omitempty"` // local or remote: what runs (auto picks one per board)
	State       string  `json:"state"`            // off, idle, working, paused, unavailable
	Reason      string  `json:"reason,omitempty"` // why paused/unavailable
	Queue       int     `json:"queue"`
	Done        uint64  `json:"done"`
	Failed      uint64  `json:"failed"`
	Skipped     uint64  `json:"skipped"` // not a WAV recording, too short, file gone
	DroppedFull uint64  `json:"dropped_full"`
	DroppedAge  uint64  `json:"dropped_age"`
	Threads     int     `json:"threads,omitempty"`
	RTF         float64 `json:"rtf,omitempty"` // mean real-time factor of the last clips
	Model       string  `json:"model,omitempty"`
	Binary      bool    `json:"binary_found"`
	ModelFound  bool    `json:"model_found"`
	Board       string  `json:"board,omitempty"`
	Suggest     string  `json:"suggest,omitempty"` // local or remote for this board
	LastError   string  `json:"last_error,omitempty"`
	// VocabularyDefault is the built-in term list of the configured language (what the settings field shows
	// until the operator writes his own).
	VocabularyDefault []string `json:"vocabulary_default,omitempty"`
}

// States.
const (
	StateOff         = "off"
	StateIdle        = "idle"
	StateWorking     = "working"
	StatePaused      = "paused"
	StateUnavailable = "unavailable"
)

// Errors of Request.
var (
	ErrOff    = errors.New("transcribe: transcription is off")
	ErrNoFile = errors.New("transcribe: the transmission has no recording")
)

// minClip is the shortest recording worth sending (Whisper invents words on very short noise).
const minClip = 400 * time.Millisecond

// NewService returns a stopped service; call Apply with the configuration, then Run.
func NewService(o ServiceOptions) *Service {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Detect == nil {
		o.Detect = Detect
	}
	if o.NewEngine == nil {
		o.NewEngine = defaultEngine(o)
	}
	return &Service{o: o, queue: NewQueue(o.QueueMax, 0), wake: make(chan struct{}, 1),
		st: Status{Mode: "off", State: StateOff}}
}

func defaultEngine(o ServiceOptions) func(t config.Transcription, f Found, threads int) Engine {
	return func(t config.Transcription, f Found, threads int) Engine {
		if t.Mode == "remote" { // Apply resolves "auto" to local or remote before building the engine
			return &Remote{URL: t.URL, Model: t.Model}
		}
		return NewLocal(LocalOptions{Binary: f.Binary, Model: f.Model, Name: f.Name, Threads: threads,
			Language: lang(t.Language), Logf: o.Logf})
	}
}

func lang(l string) string {
	if l == "" {
		return "auto"
	}
	return l
}

// Apply takes a new configuration: the engine is rebuilt when the mode, model, address, binary or language changed.
func (s *Service) Apply(c *config.Config) {
	t := c.Transcription
	s.queue.SetMaxAge(time.Duration(t.MaxAgeH) * time.Hour)
	s.mu.Lock()
	same := s.eng != nil && s.cfg.Mode == t.Mode && s.cfg.Model == t.Model && s.cfg.URL == t.URL &&
		s.cfg.Binary == t.Binary && s.cfg.Language == t.Language && s.cfg.Threads == t.Threads
	old := s.eng
	s.cfg = t
	if same {
		s.mu.Unlock()
		return
	}
	s.eng = nil
	s.st.Mode = t.Mode
	if t.Mode == "off" || t.Mode == "" {
		s.st.State, s.st.Reason = StateOff, ""
		s.mu.Unlock()
		closeEngine(old)
		return
	}
	f := s.o.Detect(t.Binary, t.Model, s.o.DataDir)
	eff := effectiveMode(t, f)
	threads := t.Threads
	if threads <= 0 {
		threads = 1
		if s.o.Budget != nil {
			threads = s.o.Budget.Threads()
		}
		if f.MaxThreads > 0 {
			threads = min(threads, f.MaxThreads)
		}
	}
	s.found, s.threads = f, threads
	s.st.Board, s.st.Suggest, s.st.Binary, s.st.ModelFound = f.Board, f.Suggest, f.Binary != "", f.Model != ""
	s.st.Model, s.st.Threads, s.st.LastError, s.st.Engine = f.Name, threads, "", eff
	if eff == "remote" {
		s.st.Model, s.st.Threads = t.Model, 0
	}
	if eff == "local" {
		if err := f.errNotFound(); err != nil {
			s.st.State, s.st.Reason = StateUnavailable, err.Error()
		} else {
			s.st.State, s.st.Reason = StateIdle, ""
		}
	} else {
		s.st.State, s.st.Reason = StateIdle, ""
	}
	te := t
	te.Mode = eff
	s.eng = s.o.NewEngine(te, f, threads)
	s.mu.Unlock()
	closeEngine(old)
	s.poke()
}

// effectiveMode resolves "auto": local where the board runs Whisper well enough and whisper-server and the model are
// installed; else remote when an address is configured; else local (reported unavailable with what is missing).
func effectiveMode(t config.Transcription, f Found) string {
	if t.Mode != "auto" {
		return t.Mode
	}
	if f.Suggest == "local" && f.errNotFound() == nil {
		return "local"
	}
	if t.URL != "" {
		return "remote"
	}
	return "local"
}

// active reports whether a mode transcribes.
func active(mode string) bool { return mode == "local" || mode == "remote" || mode == "auto" }

func closeEngine(e Engine) {
	if c, ok := e.(interface{ Close() error }); ok {
		_ = c.Close()
	}
}

// Close stops the engine (the local server).
func (s *Service) Close() error {
	s.mu.Lock()
	e := s.eng
	s.eng = nil
	s.mu.Unlock()
	closeEngine(e)
	return nil
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Linked is the activity log's hook: a transmission got its recording. Clips of channels that are not transcribed,
// that are not WAV, or that are too short are skipped.
func (s *Service) Linked(e activity.Entry) {
	s.mu.Lock()
	t := s.cfg
	s.mu.Unlock()
	if !active(t.Mode) {
		return
	}
	if len(t.Channels) > 0 && !contains(t.Channels, e.Channel) {
		return
	}
	if !strings.EqualFold(filepath.Ext(e.File), ".wav") || time.Duration(e.DurationMs)*time.Millisecond < minClip {
		s.count(func(st *Status) { st.Skipped++ })
		return
	}
	s.queue.Push(Job{ID: e.ID, Channel: e.Channel, Path: e.File, Queued: s.o.Now()})
	s.poke()
}

// Request queues one transmission at the operator's request (any channel, never dropped for age). It returns the
// position in the queue.
func (s *Service) Request(ctx context.Context, id int64) (int, error) {
	s.mu.Lock()
	mode := s.cfg.Mode
	s.mu.Unlock()
	if !active(mode) {
		return 0, ErrOff
	}
	e, err := s.o.Store.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	if e.File == "" {
		return 0, ErrNoFile
	}
	if !strings.EqualFold(filepath.Ext(e.File), ".wav") {
		return 0, fmt.Errorf("%w: only WAV recordings can be transcribed", ErrClip)
	}
	pos := s.queue.Push(Job{ID: e.ID, Channel: e.Channel, Path: e.File, Queued: s.o.Now(), Manual: true})
	s.poke()
	return pos, nil
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Service) count(f func(*Status)) {
	s.mu.Lock()
	f(&s.st)
	s.mu.Unlock()
}

// Status returns the current state and counters.
func (s *Service) Status() Status {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	st.Queue = s.queue.Len()
	st.DroppedFull, st.DroppedAge = s.queue.Dropped()
	if st.Mode != "" && st.Mode != "off" {
		st.VocabularyDefault = DefaultVocabulary(s.o.Config().Transcription.Language)
	}
	return st
}

// Run works until ctx ends: a clip whenever the queue has one and the budget allows, a look every second otherwise.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	retryAt := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-tick.C:
		}
		for ctx.Err() == nil && s.o.Now().After(retryAt) {
			did, unavailable := s.Step(ctx)
			if unavailable {
				retryAt = s.o.Now().Add(10 * time.Second)
				break
			}
			if !did {
				break
			}
		}
	}
}

// Step transcribes at most one clip. did = a clip was taken; unavailable = the engine could not run (the clip went
// back to the head of the queue).
func (s *Service) Step(ctx context.Context) (did, unavailable bool) {
	s.mu.Lock()
	eng, t := s.eng, s.cfg
	s.mu.Unlock()
	if eng == nil || s.queue.Len() == 0 {
		s.setState(StateIdle, "", eng != nil)
		return false, false
	}
	if s.o.Budget != nil {
		if ok, why := s.o.Budget.Check(s.o.Now()); !ok {
			s.setState(StatePaused, why, true)
			return false, false
		}
	}
	job, ok := s.queue.Pop(s.o.Now())
	if !ok {
		return false, false
	}
	e, err := s.o.Store.Get(ctx, job.ID)
	if err != nil || e.File == "" {
		s.count(func(st *Status) { st.Skipped++ }) // pruned, or the recording was deleted by retention
		return true, false
	}
	path := e.File
	if !filepath.IsAbs(path) && s.o.DataDir != "" {
		path = filepath.Join(s.o.DataDir, path)
	}
	cfg := s.o.Config()
	label := e.Channel
	for _, ch := range cfg.Channels {
		if ch.ID == e.Channel && ch.Label != "" {
			label = ch.Label
		}
	}
	var calls []string
	for _, a := range e.Aircraft {
		calls = append(calls, a.Callsign)
	}
	s.setState(StateWorking, "", true)
	res, err := eng.Transcribe(ctx, Clip{ID: e.ID, Channel: e.Channel, Path: path, Language: lang(t.Language),
		Prompt: PromptWith(label, t.Language, calls, t.Vocabulary)})
	switch {
	case errors.Is(err, ErrUnavailable) || (err != nil && ctx.Err() != nil):
		s.queue.Requeue(job)
		s.count(func(st *Status) { st.State, st.Reason, st.LastError = StateUnavailable, "engine", err.Error() })
		return true, true
	case err != nil:
		s.count(func(st *Status) { st.Failed++; st.LastError = err.Error() })
		s.o.Logf("airband transcription: %d: %v", e.ID, err)
		return true, false
	}
	text := res.Text
	if t.CorrectOn() {
		if fixed, n := Correct(text, calls); n > 0 {
			s.o.Logf("airband transcription: %d: corrected %d place(s): %q -> %q", e.ID, n, text, fixed)
			text = fixed
		}
	}
	tr := activity.Transcript{Text: text, Confidence: res.Confidence, Language: res.Language, ProcMs: res.ProcMs,
		Engine: res.Engine, Model: res.Model, At: s.o.Now()}
	if err := s.o.Store.SetTranscript(context.WithoutCancel(ctx), e.ID, tr); err != nil {
		s.count(func(st *Status) { st.Failed++; st.LastError = err.Error() })
		return true, false
	}
	if s.o.OnTranscript != nil {
		s.notify(e, tr)
	}
	s.count(func(st *Status) {
		st.Done++
		if r := res.RTF(); r > 0 {
			if st.RTF == 0 {
				st.RTF = r
			} else {
				st.RTF = 0.8*st.RTF + 0.2*r
			}
			st.RTF = float64(int(st.RTF*1000+0.5)) / 1000
		}
	})
	return true, false
}

// setState records idle/paused/working, keeping "unavailable" from Apply while no engine runs.
func (s *Service) setState(state, reason string, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.State == StateOff || (!active && s.st.State == StateUnavailable) {
		return
	}
	if state == StateIdle && s.st.State == StateUnavailable && s.st.Reason != "engine" {
		return // binary or model missing: stays unavailable until the configuration changes
	}
	s.st.State, s.st.Reason = state, reason
}

// notify calls OnTranscript; a panic of the hook is logged, never allowed to stop the worker.
func (s *Service) notify(e activity.Entry, t activity.Transcript) {
	defer func() {
		if p := recover(); p != nil {
			s.o.Logf("airband transcription: hook for %d: %v", e.ID, p)
		}
	}()
	s.o.OnTranscript(e, t)
}

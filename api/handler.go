// Package api is the receiver's HTTP/WebSocket API: a stdlib
// http.ServeMux handler mounted at "/" by the standalone binary and
// under "/airband/" by the host (behind the host's own auth, with the
// standalone login switched off). Every route lives under /api/v1/airband/.
//
// Polled endpoints (status, devices, plan, channels, outputs, config) are
// served from memory: engine/router snapshots and the ConfigStore's atomic
// pointer — never the disk. GET activity and
// the recordings routes do touch the database/disk and are not polled: the UI
// loads them on entry and on an operator action, and follows live activity
// through ws/events.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jmceara/fd-airband/activity"
	"github.com/jmceara/fd-airband/config"
	"github.com/jmceara/fd-airband/counters"
	"github.com/jmceara/fd-airband/engine"
	"github.com/jmceara/fd-airband/output"
	"github.com/jmceara/fd-sdr/device"
	"github.com/jmceara/fd-sdr/eeprom"
)

// Prefix is the root of every route.
const Prefix = "/api/v1/airband/"

// Options configures New.
type Options struct {
	// Shared reports the receivers using a dongle of this one (nil: none can).
	Shared func() []SharedUse
	Engine *engine.Engine // required
	Config *ConfigStore   // required
	// Router gives outputs their live status (nil: outputs show config only).
	Router *output.Router
	// Live serves ws/audio (nil: ws/audio answers 503).
	Live *output.LiveHub
	// Activity serves GET activity and the recordings routes (nil: 503).
	Activity *activity.Store
	// Counters serves GET counters and POST counters/reset: the Activity counters kept forever (nil: 503).
	Counters *counters.Counter
	// Devices lists detected dongles and runs rescans (nil: configured ones only).
	Devices *device.Manager
	// Remote tests a remote receiver's address (POST devices/remote/test; nil answers 503).
	Remote RemoteProber
	// Identity renames a dongle (its serial in the EEPROM, optionally its manufacturer and product): the
	// handler of package eeprom of the SDR library is served under devices/identity/ (nil answers 503).
	Identity *eeprom.Service
	// RecordingDirs are directories outside the configuration whose files may
	// be served as recordings too (the emergency watch's forced recordings).
	RecordingDirs []string
	// Aircraft says the host supplies aircraft positions: the "who was on the
	// air" correlation is available (shown in GET status).
	Aircraft bool
	// Station gives the host's own station position, the centre of GET suggest when the configuration has no
	// station (nil: only the configured one).
	Station func() (lat, lon float64, ok bool)
	// Transcriber is the speech-to-text queue: POST transcribe/{id} and the transcription block of GET status
	// (nil: 503 / absent).
	Transcriber Transcriber
	// Keywords feeds the "kw" frames of ws/events: the transcripts that contain one of the operator's words
	// (nil: no such frames).
	Keywords KeywordFeed
	// ATIS serves GET atis: the spoken ATIS of the configured channels as data (nil: an empty list).
	ATIS ATISFeed
	// Snippets serves the IQ snippets routes and their status (nil: 503).
	Snippets *output.IQSnippets
	// BaseDir resolves a relative file-output dir, exactly as
	// output.RecorderOptions.BaseDir: recordings are served only from inside
	// a configured file output's directory.
	BaseDir string
	// Standalone enables the built-in login when the config's
	// web.auth.enabled is true. The host sets false: it authenticates
	// requests before they reach this handler.
	Standalone bool
	// SessionTTL is the login lifetime, renewed on use (default 7 days).
	SessionTTL time.Duration
	// BcryptCost overrides bcrypt.DefaultCost (tests use bcrypt.MinCost).
	BcryptCost int
	// Logf receives operational messages (nil = discarded).
	Logf func(format string, args ...any)
	// Now is the clock (tests); default time.Now.
	Now func() time.Time
}

// Handler is the API. Close ends every WebSocket.
type Handler struct {
	o    Options
	mux  *http.ServeMux
	auth *auth
	// ident serves devices/identity/ (the rename of a dongle's EEPROM identity).
	ident http.Handler

	ctx      context.Context
	cancel   context.CancelFunc
	wsMu     sync.Mutex
	wsClosed bool
	streams  map[string]*liveStream // running live/stream answers, under wsMu
	wg       sync.WaitGroup         // WebSocket loops

	cntC countersCache // GET counters answers, 30 s
}

// New returns the API handler.
func New(o Options) (*Handler, error) {
	if o.Engine == nil || o.Config == nil {
		return nil, errors.New("api: Options.Engine and Options.Config are required")
	}
	if o.SessionTTL <= 0 {
		o.SessionTTL = 7 * 24 * time.Hour
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	h := &Handler{o: o, mux: http.NewServeMux()}
	if o.Identity != nil {
		h.ident = http.StripPrefix(Prefix+"devices/identity", o.Identity.Handler())
	}
	h.ctx, h.cancel = context.WithCancel(context.Background())
	h.auth = newAuth(h)
	h.routes()
	return h, nil
}

// Close ends every WebSocket and waits for their goroutines.
func (h *Handler) Close() error {
	h.wsMu.Lock()
	h.wsClosed = true
	h.wsMu.Unlock()
	h.cancel()
	h.wg.Wait()
	return nil
}

func (h *Handler) routes() {
	m := h.mux
	r := func(pattern string, f http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		m.HandleFunc(method+" "+Prefix+path, f)
	}
	r("GET auth", h.auth.getStatus)
	r("POST auth/setup", h.auth.setup)
	r("POST auth/login", h.auth.login)
	r("POST auth/logout", h.auth.logout)
	r("PUT auth/password", h.auth.changePassword)

	r("GET status", h.getStatus)
	r("GET config", h.getConfig)
	r("PUT config", h.putConfig)
	r("POST config/revert", h.postConfigRevert)
	r("GET devices", h.getDevices)
	r("POST devices/rescan", h.rescanDevices)
	m.HandleFunc(Prefix+"devices/identity/", h.identity)
	r("POST devices/remote/test", h.postRemoteTest)
	r("GET channels", h.getChannels)
	r("POST channels", h.postChannel)
	r("PUT channels/{id}", h.putChannel)
	r("DELETE channels/{id}", h.deleteChannel)
	r("GET outputs", h.getOutputs)
	r("POST outputs", h.postOutput)
	r("PUT outputs/{id}", h.putOutput)
	r("DELETE outputs/{id}", h.deleteOutput)
	r("GET plan", h.getPlan)
	r("GET atis", h.getATIS)
	r("GET activity", h.getActivity)
	r("GET activity/summary", h.getActivitySummary)
	r("GET counters", h.getCounters)
	r("POST counters/reset", h.postCountersReset)
	r("GET recordings/{id}", h.getRecording)
	r("DELETE recordings/{id}", h.deleteRecording)
	r("POST calibrate/ppm", h.postCalibratePPM)
	r("GET iq-snippets", h.getSnippets)
	r("GET iq-snippets/file", h.getSnippetFile)
	r("GET suggest", h.getSuggest)
	r("POST transcribe/{id}", h.postTranscribe)
	r("GET transcription/presets", h.getTranscriptionPresets)
	r("GET discovery", h.getDiscovery)
	r("DELETE discovery/{freq}", h.deleteDiscovery)
	r("POST import/rtl-airband", h.postImportRTLAirband)
	r("GET export", h.getExport)
	r("POST import/config", h.postImportConfig)
	r("POST import/channels-csv", h.postImportChannelsCSV)

	r("GET ws/spectrum", h.wsSpectrum)
	r("GET ws/audio", h.wsAudio)
	r("GET ws/events", h.wsEvents)
	r("GET live/stream", h.getLiveStream)
	r("POST live/stream/{sid}", h.postLiveStream)
}

// ServeHTTP authenticates (standalone mode) and routes.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.auth.allow(w, r) {
		return
	}
	h.mux.ServeHTTP(w, r)
}

// errorBody is every error response.
type errorBody struct {
	Error   string              `json:"error"`
	Message string              `json:"message,omitempty"`
	Fields  []config.FieldError `json:"fields,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorBody{Error: code, Message: msg})
}

// writeUpdateError maps a ConfigStore.Update error.
func writeUpdateError(w http.ResponseWriter, err error) {
	var ve *config.ValidationError
	var he *httpError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: "invalid", Message: "validation failed", Fields: ve.Errors})
	case errors.As(err, &he):
		writeError(w, he.status, he.code, he.msg)
	default:
		writeError(w, http.StatusInternalServerError, "save_failed", err.Error())
	}
}

// httpError is returned from an Update mutator to answer with a status.
type httpError struct {
	status    int
	code, msg string
}

func (e *httpError) Error() string { return e.msg }

func errNotFound(what string) error {
	return &httpError{status: http.StatusNotFound, code: "not_found", msg: what + " not found"}
}

// maxBody bounds a JSON request body.
const maxBody = 1 << 20

// readJSON decodes a JSON body strictly (unknown keys are errors). It demands
// a JSON content type, which also keeps cross-site HTML forms out.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json", err.Error())
		return false
	}
	return true
}

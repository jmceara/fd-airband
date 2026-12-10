package api

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/jmceara/fd-airband/config"
)

// Standalone login: one admin password, stored as a
// bcrypt hash in airband.json (web.auth.password_hash, never sent out), set
// through POST auth/setup on first use; a login gives an in-memory session
// cookie (a restart logs everyone out). The host disables all of it
// (Options.Standalone false) because it authenticates before this handler.

// SessionCookie is the session cookie's name.
const SessionCookie = "airband_session"

// Password limits (bcrypt reads at most 72 bytes).
const (
	MinPassword = 8
	MaxPassword = 72
)

// Login throttling: after loginBurst failures from one address within
// loginWindow, further attempts are refused until the window passes.
const (
	loginBurst  = 5
	loginWindow = 5 * time.Minute
)

type auth struct {
	h *Handler

	mu       sync.Mutex
	sessions map[string]time.Time // token → expiry
	fails    map[string][]time.Time
}

func newAuth(h *Handler) *auth {
	return &auth{h: h, sessions: map[string]time.Time{}, fails: map[string][]time.Time{}}
}

// active: the login is enforced.
func (a *auth) active() bool {
	return a.h.o.Standalone && a.h.o.Config.Current().Web.Auth.Enabled
}

func (a *auth) configured() bool {
	return a.h.o.Config.Current().Web.Auth.PasswordHash != ""
}

// allow lets r through, or answers 401 and returns false.
func (a *auth) allow(w http.ResponseWriter, r *http.Request) bool {
	if !a.active() || strings.HasPrefix(r.URL.Path, Prefix+"auth") {
		return true
	}
	if !a.configured() {
		writeError(w, http.StatusUnauthorized, "setup_required", "set the admin password first (POST auth/setup)")
		return false
	}
	if a.valid(r) {
		return true
	}
	writeError(w, http.StatusUnauthorized, "unauthorized", "login required")
	return false
}

// Access is what a request may be given of the interface itself (the HTML, scripts and styles; the API has its own
// answer, see allow).
type Access int

const (
	// AccessOpen: serve the interface (no login enforced, or r carries a valid session).
	AccessOpen Access = iota
	// AccessLogin: serve only the sign-in page.
	AccessLogin
	// AccessSetup: serve only the page that chooses the first administrator password.
	AccessSetup
)

// Access decides what r may be given of the interface. The decision is the server's, taken before a byte of the
// interface is sent: a page that hides itself afterwards has already been delivered to whoever asked.
func (h *Handler) Access(r *http.Request) Access {
	a := h.auth
	switch {
	case !a.active():
		return AccessOpen
	case !a.configured():
		return AccessSetup
	case a.valid(r):
		return AccessOpen
	}
	return AccessLogin
}

// valid checks and renews the session cookie of r.
func (a *auth) valid(r *http.Request) bool {
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return false
	}
	now := a.h.o.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[c.Value]
	if !ok || !now.Before(exp) {
		delete(a.sessions, c.Value)
		return false
	}
	a.sessions[c.Value] = now.Add(a.h.o.SessionTTL)
	return true
}

type authStatus struct {
	Enabled       bool `json:"enabled"`        // the login is enforced
	SetupRequired bool `json:"setup_required"` // no admin password yet
	LoggedIn      bool `json:"logged_in"`
}

func (a *auth) status(r *http.Request) authStatus {
	if !a.active() {
		return authStatus{LoggedIn: true}
	}
	return authStatus{Enabled: true, SetupRequired: !a.configured(), LoggedIn: a.configured() && a.valid(r)}
}

func (a *auth) getStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.status(r))
}

type passwordBody struct {
	Password string `json:"password"`
	Current  string `json:"current,omitempty"` // PUT auth/password
}

func checkPassword(w http.ResponseWriter, p string) bool {
	if len(p) < MinPassword || len(p) > MaxPassword {
		writeError(w, http.StatusUnprocessableEntity, "weak_password", "the password must have 8 to 72 bytes")
		return false
	}
	return true
}

func (a *auth) cost() int {
	if a.h.o.BcryptCost > 0 {
		return a.h.o.BcryptCost
	}
	return bcrypt.DefaultCost
}

// setup sets the first admin password and logs the caller in.
func (a *auth) setup(w http.ResponseWriter, r *http.Request) {
	if !a.h.o.Standalone {
		writeError(w, http.StatusNotFound, "not_found", "login is handled by the host")
		return
	}
	var b passwordBody
	if !readJSON(w, r, &b) || !checkPassword(w, b.Password) {
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(b.Password), a.cost())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash_failed", err.Error())
		return
	}
	_, err = a.h.o.Config.Update(func(c *config.Config) error {
		if c.Web.Auth.PasswordHash != "" {
			return &httpError{status: http.StatusConflict, code: "already_set", msg: "the admin password is already set"}
		}
		c.Web.Auth.PasswordHash = config.Secret(hash)
		return nil
	})
	if err != nil {
		writeUpdateError(w, err)
		return
	}
	a.h.o.Logf("airband: admin password set")
	a.issue(w, r)
	writeJSON(w, http.StatusOK, authStatus{Enabled: a.active(), LoggedIn: true})
}

func (a *auth) login(w http.ResponseWriter, r *http.Request) {
	if !a.active() {
		writeJSON(w, http.StatusOK, authStatus{LoggedIn: true})
		return
	}
	if !a.configured() {
		writeError(w, http.StatusUnauthorized, "setup_required", "set the admin password first (POST auth/setup)")
		return
	}
	ip := clientIP(r)
	if a.throttled(ip) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed logins; wait a few minutes")
		return
	}
	var b passwordBody
	if !readJSON(w, r, &b) {
		return
	}
	hash := []byte(a.h.o.Config.Current().Web.Auth.PasswordHash)
	if bcrypt.CompareHashAndPassword(hash, []byte(b.Password)) != nil {
		a.fail(ip)
		writeError(w, http.StatusUnauthorized, "bad_password", "wrong password")
		return
	}
	a.issue(w, r)
	writeJSON(w, http.StatusOK, authStatus{Enabled: true, LoggedIn: true})
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	w.WriteHeader(http.StatusNoContent)
}

// changePassword needs a session and the current password; every other
// session ends.
func (a *auth) changePassword(w http.ResponseWriter, r *http.Request) {
	if !a.active() || !a.configured() {
		writeError(w, http.StatusNotFound, "not_found", "the built-in login is not in use")
		return
	}
	if !a.valid(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login required")
		return
	}
	var b passwordBody
	if !readJSON(w, r, &b) || !checkPassword(w, b.Password) {
		return
	}
	ip := clientIP(r)
	if a.throttled(ip) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed attempts; wait a few minutes")
		return
	}
	old := []byte(a.h.o.Config.Current().Web.Auth.PasswordHash)
	if bcrypt.CompareHashAndPassword(old, []byte(b.Current)) != nil {
		a.fail(ip)
		writeError(w, http.StatusUnauthorized, "bad_password", "wrong current password")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(b.Password), a.cost())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash_failed", err.Error())
		return
	}
	if _, err := a.h.o.Config.Update(func(c *config.Config) error {
		c.Web.Auth.PasswordHash = config.Secret(hash)
		return nil
	}); err != nil {
		writeUpdateError(w, err)
		return
	}
	a.mu.Lock()
	clear(a.sessions)
	a.mu.Unlock()
	a.issue(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// issue starts a session and sets its cookie.
func (a *auth) issue(w http.ResponseWriter, r *http.Request) {
	var b [32]byte
	_, _ = rand.Read(b[:])
	tok := hex.EncodeToString(b[:])
	now := a.h.o.Now()
	a.mu.Lock()
	for k, exp := range a.sessions { // drop expired ones while here
		if !now.Before(exp) {
			delete(a.sessions, k)
		}
	}
	a.sessions[tok] = now.Add(a.h.o.SessionTTL)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: int(a.h.o.SessionTTL / time.Second)})
}

func (a *auth) throttled(ip string) bool {
	now := a.h.o.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	l := a.fails[ip]
	k := 0
	for _, t := range l {
		if now.Sub(t) < loginWindow {
			l[k] = t
			k++
		}
	}
	if k == 0 {
		delete(a.fails, ip)
		return false
	}
	a.fails[ip] = l[:k]
	return k >= loginBurst
}

func (a *auth) fail(ip string) {
	a.mu.Lock()
	a.fails[ip] = append(a.fails[ip], a.h.o.Now())
	a.mu.Unlock()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/jmceara/fd-airband/config"
)

func sessionOf(t *testing.T, r resp) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: r.hdr}).Cookies() {
		if c.Name == SessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("cookie flags %+v", c)
			}
			return c
		}
	}
	t.Fatalf("no session cookie in %v", r.hdr)
	return nil
}

func TestAuth_StandaloneFirstUseLoginLogout(t *testing.T) {
	r := newRig(t, rigOpts{standalone: true})
	var st authStatus
	r.expect("GET", "auth", nil, 200).json(t, &st)
	if !st.Enabled || !st.SetupRequired || st.LoggedIn {
		t.Fatalf("fresh status %+v", st)
	}
	var eb errorBody
	r.expect("GET", "status", nil, http.StatusUnauthorized).json(t, &eb)
	if eb.Error != "setup_required" {
		t.Fatalf("before setup: %+v", eb)
	}
	r.expect("POST", "auth/setup", passwordBody{Password: "short"}, http.StatusUnprocessableEntity)
	set := r.expect("POST", "auth/setup", passwordBody{Password: "correct horse"}, 200)
	sess := sessionOf(t, set)
	r.expect("POST", "auth/setup", passwordBody{Password: "another one"}, http.StatusConflict)

	saved, _ := config.Load(filepath.Join(r.dir, "airband.json"))
	if bcrypt.CompareHashAndPassword([]byte(saved.Web.Auth.PasswordHash), []byte("correct horse")) != nil {
		t.Fatal("the bcrypt hash was not saved")
	}
	if got := r.do("GET", "status", nil, sess); got.code != 200 {
		t.Fatalf("with session: %d %s", got.code, got.body)
	}
	r.expect("GET", "status", nil, http.StatusUnauthorized)
	if got := r.do("GET", "config", nil, sess); strings.Contains(string(got.body), "$2a$") {
		t.Fatal("hash sent out")
	}

	r.do("POST", "auth/logout", nil, sess)
	if got := r.do("GET", "status", nil, sess); got.code != http.StatusUnauthorized {
		t.Fatalf("after logout: %d", got.code)
	}
	r.expect("POST", "auth/login", passwordBody{Password: "wrong password"}, http.StatusUnauthorized)
	sess = sessionOf(t, r.expect("POST", "auth/login", passwordBody{Password: "correct horse"}, 200))

	// Change the password: needs the current one; old sessions end.
	other := sessionOf(t, r.expect("POST", "auth/login", passwordBody{Password: "correct horse"}, 200))
	if got := r.do("PUT", "auth/password", passwordBody{Current: "nope nope", Password: "battery staple"}, sess); got.code != http.StatusUnauthorized {
		t.Fatalf("change with a wrong current: %d", got.code)
	}
	ch := r.do("PUT", "auth/password", passwordBody{Current: "correct horse", Password: "battery staple"}, sess)
	if ch.code != http.StatusNoContent {
		t.Fatalf("change: %d %s", ch.code, ch.body)
	}
	if got := r.do("GET", "status", nil, other); got.code != http.StatusUnauthorized {
		t.Error("another session survived the password change")
	}
	if got := r.do("GET", "status", nil, sessionOf(t, ch)); got.code != 200 {
		t.Error("the changer's new session does not work")
	}
	r.expect("POST", "auth/login", passwordBody{Password: "battery staple"}, 200)
}

func TestAuth_LoginThrottled(t *testing.T) {
	r := newRig(t, rigOpts{standalone: true})
	r.expect("POST", "auth/setup", passwordBody{Password: "correct horse"}, 200)
	for range loginBurst {
		r.expect("POST", "auth/login", passwordBody{Password: "guess guess"}, http.StatusUnauthorized)
	}
	r.expect("POST", "auth/login", passwordBody{Password: "correct horse"}, http.StatusTooManyRequests)
}

// Mounted in the host (Standalone false) or with web.auth.enabled false,
// nothing asks for a login: the host decides.
func TestAuth_DisabledModes(t *testing.T) {
	embedded := newRig(t, rigOpts{})
	embedded.expect("GET", "status", nil, 200)
	var st authStatus
	embedded.expect("GET", "auth", nil, 200).json(t, &st)
	if st.Enabled || !st.LoggedIn {
		t.Errorf("embedded status %+v", st)
	}
	embedded.expect("POST", "auth/setup", passwordBody{Password: "correct horse"}, http.StatusNotFound)

	c := config.Default()
	c.Web.Auth.Enabled = false
	off := newRig(t, rigOpts{standalone: true, initial: c})
	off.expect("GET", "status", nil, 200)
}

// TestAccessDecidesBeforeTheInterfaceIsSent: no password yet = the setup page; a password without a session = the
// sign-in page; a valid session (or no login enforced) = the interface.
func TestAccessDecidesBeforeTheInterfaceIsSent(t *testing.T) {
	r := newRig(t, rigOpts{standalone: true})
	get := func(c *http.Cookie) Access {
		req := httptest.NewRequest("GET", "/", nil)
		if c != nil {
			req.AddCookie(c)
		}
		return r.h.Access(req)
	}
	if got := get(nil); got != AccessSetup {
		t.Fatalf("first use = %d, want setup", got)
	}
	sess := sessionOf(t, r.expect("POST", "auth/setup", passwordBody{Password: "correct horse"}, 200))
	if got := get(sess); got != AccessOpen {
		t.Fatalf("with a session = %d, want open", got)
	}
	if got := get(nil); got != AccessLogin {
		t.Fatalf("without a session = %d, want login", got)
	}
	open := newRig(t, rigOpts{})
	if got := open.h.Access(httptest.NewRequest("GET", "/", nil)); got != AccessOpen {
		t.Fatalf("host-authenticated = %d, want open", got)
	}
}

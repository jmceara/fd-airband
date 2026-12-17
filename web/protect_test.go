package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func gated(a Access) http.Handler {
	return Protect(Handler(), func(*http.Request) Access { return a })
}

// TestProtect_NoInterfaceWithoutSession is the guard of the login: with no session the server sends none of the
// interface (not a byte of any embedded file) and only the sign-in page, which has none of the application in it.
func TestProtect_NoInterfaceWithoutSession(t *testing.T) {
	for _, a := range []Access{AccessLogin, AccessSetup} {
		h := gated(a)
		err := fs.WalkDir(FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			body, err := fs.ReadFile(FS(), p)
			if err != nil || len(body) < 40 {
				return err
			}
			for _, path := range []string{"/" + p, "/./" + p, "/" + strings.ToUpper(p)} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				if rec.Code == http.StatusOK && p != "index.html" {
					t.Errorf("access %d: GET %s = 200", a, path)
				}
				// the middle and the end: the beginning of every HTML file is the same boilerplate
				mid := len(body) / 2
				if bytes.Contains(rec.Body.Bytes(), body[mid:mid+40]) || bytes.Contains(rec.Body.Bytes(), body[len(body)-40:]) {
					t.Errorf("access %d: GET %s carries a part of %s", a, path, p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestProtect_SignInPageHasNoApplication(t *testing.T) {
	for _, tc := range []struct {
		a    Access
		mode string
	}{{AccessLogin, `data-mode="login"`}, {AccessSetup, `data-mode="setup"`}} {
		for _, path := range []string{"/", "/index.html"} {
			rec := httptest.NewRecorder()
			gated(tc.a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			body := rec.Body.String()
			if rec.Code != http.StatusOK || !strings.Contains(body, tc.mode) {
				t.Fatalf("GET %s = %d, want the %s page: %s", path, rec.Code, tc.mode, body)
			}
			for _, banned := range []string{"x-data", "js/app.js", "locales", "examples", "specWrap", "tabs", "third_party"} {
				if strings.Contains(body, banned) {
					t.Errorf("sign-in page mentions %q", banned)
				}
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control = %q", cc)
			}
		}
		for _, path := range []string{"/_login.js", "/_login.css"} {
			rec := httptest.NewRecorder()
			gated(tc.a).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Errorf("GET %s = %d", path, rec.Code)
			}
		}
	}
}

func TestProtect_OtherPathsAreRefusedWithoutBody(t *testing.T) {
	for _, path := range []string{"/js/app.js", "/locales/en.json", "/examples.json", "/css/app.css", "/nothing", "/login/login.html"} {
		rec := httptest.NewRecorder()
		gated(AccessLogin).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized || rec.Body.Len() != 0 {
			t.Errorf("GET %s = %d with %d bytes, want 401 and none", path, rec.Code, rec.Body.Len())
		}
	}
}

func TestProtect_OpenServesTheInterface(t *testing.T) {
	rec := httptest.NewRecorder()
	gated(AccessOpen).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "specWrap") {
		t.Fatalf("GET / = %d, want the interface", rec.Code)
	}
}

// TestFavicon_ServedWithAndWithoutSession: the tab icon is part of the interface and of the sign-in page, so
// the visitor without a session gets it too.
func TestFavicon_ServedWithAndWithoutSession(t *testing.T) {
	for _, f := range []string{"icon.ico", "icon-32.png", "icon-180.png"} {
		rec := httptest.NewRecorder()
		gated(AccessOpen).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+f, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("open: GET /%s = %d, %d bytes", f, rec.Code, rec.Body.Len())
		}
		rec = httptest.NewRecorder()
		gated(AccessLogin).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_"+f, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("login: GET /_%s = %d, %d bytes", f, rec.Code, rec.Body.Len())
		}
	}
	for _, page := range []string{"index.html", "login/login.html"} {
		b, err := fs.ReadFile(own, page)
		if err != nil {
			b, err = fs.ReadFile(loginFS, page)
		}
		if err != nil || !strings.Contains(string(b), `rel="icon"`) || !strings.Contains(string(b), "apple-touch-icon") {
			t.Errorf("%s has no favicon link: %v", page, err)
		}
	}
}

package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// Access is what a request may be given of the interface.
type Access int

const (
	// AccessOpen: the whole interface.
	AccessOpen Access = iota
	// AccessLogin: the sign-in page only.
	AccessLogin
	// AccessSetup: the page that chooses the first administrator password only.
	AccessSetup
)

// loginFS holds the sign-in page and its two files. They are all that anybody without a session is given: no
// script of the application, no text of its screens, no map, no example data.
//
//go:embed login
var loginFS embed.FS

// loginAssets are the paths served to a visitor without a session, with their content type.
var loginAssets = map[string]string{
	"/_login.js":     "text/javascript; charset=utf-8",
	"/_login.css":    "text/css; charset=utf-8",
	"/_icon.ico":     "image/x-icon",
	"/_icon-32.png":  "image/png",
	"/_icon-180.png": "image/png",
}

// loginCSP: the page has no inline script and talks only to its own origin.
const loginCSP = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Protect puts a gate in front of the interface. access is asked for every request: AccessOpen passes it to next;
// otherwise the visitor receives the sign-in page for "/" and its own script and style, and 401 with no body for
// every other path. The decision is the server's, taken before anything of the interface is sent.
func Protect(next http.Handler, access func(*http.Request) Access) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := access(r)
		if a == AccessOpen {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", loginCSP)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if ct, ok := loginAssets[r.URL.Path]; ok {
			serveLogin(w, r, strings.TrimPrefix(r.URL.Path, "/"), ct, "")
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			mode := "login"
			if a == AccessSetup {
				mode = "setup"
			}
			serveLogin(w, r, "login.html", "text/html; charset=utf-8", mode)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
}

func serveLogin(w http.ResponseWriter, r *http.Request, name, contentType, mode string) {
	b, err := fs.ReadFile(loginFS, "login/"+strings.TrimPrefix(name, "_"))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if mode != "" {
		b = []byte(strings.Replace(string(b), `data-mode="login"`, `data-mode="`+mode+`"`, 1))
	}
	w.Header().Set("Content-Type", contentType)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(b)
}

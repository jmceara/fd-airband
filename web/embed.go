// Package web is the receiver's browser UI: static HTML, CSS and JavaScript embedded in the binary
// (//go:embed, no build step, no CDN, nothing fetched from the internet). The pages talk to the API of
// github.com/jmceara/fd-airband/api with paths relative to their own directory, so the same files work when the standalone
// binary serves them at "/" and when the host serves them under "/airband/".
//
// Mounting: Handler() serves the files; mount it where the API handler is, e.g.
//
//	mux.Handle("/api/", apiHandler)          // standalone: the page is at "/"
//	mux.Handle("/", web.Handler())
//
//	mux.Handle("/airband/api/", http.StripPrefix("/airband", apiHandler))   // embedded in a host
//	mux.Handle("/airband/", http.StripPrefix("/airband", web.Handler()))
//
// The page must be loaded from a URL that ends in "/" (the host redirects "/airband" to "/airband/").
// The API's login (standalone) is not enforced on these static files: they carry no data.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/jmceara/fd-sdr/plotkit"
)

//go:embed icon.ico icon.svg icon-32.png icon-180.png index.html css fonts js locales third_party
var own embed.FS

// assets is the UI as served: this package's files composed with the plot kit of the SDR library (the
// spectrum and the waterfall: scripts, markup, styles and translations).
var assets = compose()

func compose() fs.FS {
	f, err := plotkit.Overlay(own)
	if err != nil {
		panic(err) // both sides are compiled in: a failure is a programming error the tests catch
	}
	return f
}

// FS returns the UI rooted at the folder that holds index.html.
func FS() fs.FS { return assets }

// contentTypes pins the type of every extension we ship: the Go mime package consults the operating
// system's registry on Windows, where ".js" is sometimes registered as text/plain.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".woff2": "font/woff2",
	".ico":   "image/x-icon",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".txt":   "text/plain; charset=utf-8",
}

// csp: only this origin, inline style attributes allowed (the layout uses a few), WebSockets and the audio
// worklet allowed. No inline script, no third-party host. 'unsafe-eval' is there for Alpine.js, whose standard
// build compiles directive expressions with new Function.
const csp = "default-src 'self'; script-src 'self' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self' ws: wss:; media-src 'self' blob:; worker-src 'self' blob:; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'self'"

var etags sync.Map // path -> quoted content hash

// etag identifies an embedded file by its content ("" when there is no file).
func etag(p string) string {
	name := strings.TrimPrefix(path.Clean("/"+p), "/")
	if name == "" {
		name = "index.html"
	}
	if v, ok := etags.Load(name); ok {
		return v.(string)
	}
	b, err := fs.ReadFile(assets, name)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	etags.Store(name, tag)
	return tag
}

// Handler serves the UI. Files are revalidated on every load (they change with the binary, not at runtime).
func Handler() http.Handler {
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		ext := path.Ext(r.URL.Path)
		if r.URL.Path == "/" || r.URL.Path == "" {
			ext = ".html"
		}
		if ct, ok := contentTypes[ext]; ok {
			h.Set("Content-Type", ct)
		}
		if tag := etag(r.URL.Path); tag != "" {
			h.Set("ETag", tag) // http.FileServer answers If-None-Match with 304 only on a match
		}
		files.ServeHTTP(w, r)
	})
}

package output

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseListeners(t *testing.T) {
	one := `{"icestats":{"source":{"listenurl":"http://localhost:8000/tower","listeners":3}}}`
	many := `{"icestats":{"source":[{"listenurl":"http://x:8000/a","listeners":1},{"listenurl":"http://x:8000/tower","listeners":7}]}}`
	for body, want := range map[string]int{one: 3, many: 7} {
		if n, err := parseListeners([]byte(body), "/tower"); err != nil || n != want {
			t.Errorf("got %d, %v want %d", n, err, want)
		}
	}
	if _, err := parseListeners([]byte(`{"icestats":{}}`), "/tower"); err == nil {
		t.Error("a server without the mount must be unknown, not zero")
	}
}

func TestUpdateTitleSendsTheMountAndCredentials(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		got = r.URL.Path + "|" + r.URL.Query().Get("mount") + "|" + r.URL.Query().Get("song") + "|" + user + ":" + pass
	}))
	defer srv.Close()
	e := icecastEndpoint{host: strings.TrimPrefix(srv.URL, "http://"), mount: "/tower", user: "source", pass: "pw"}
	if err := updateTitle(context.Background(), e, "Tower & Approach"); err != nil {
		t.Fatal(err)
	}
	if want := "/admin/metadata|/tower|Tower & Approach|source:pw"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/atis"
)

func TestHTTP_ATIS(t *testing.T) {
	hub := atis.NewHub()
	hub.Observe("atis", "SBGR", "information Bravo runway two seven left qnh one zero one three", time.Now())
	r := newRig(t, rigOpts{atis: hub})
	var out struct {
		Items []atis.Bulletin `json:"items"`
	}
	resp := r.expect("GET", "/atis", nil, http.StatusOK)
	resp.json(t, &out)
	if len(out.Items) != 1 || out.Items[0].Airport != "SBGR" || out.Items[0].Fields["qnh"].Value != "1013" ||
		out.Items[0].Fields["runway"].Value != "27L" {
		t.Errorf("items %+v", out.Items)
	}
}

func TestHTTP_ATIS_EmptyWithoutAFeed(t *testing.T) {
	r := newRig(t, rigOpts{})
	var out struct {
		Items []atis.Bulletin `json:"items"`
	}
	r.expect("GET", "/atis", nil, http.StatusOK).json(t, &out)
	if out.Items == nil || len(out.Items) != 0 {
		t.Errorf("items %+v", out.Items)
	}
}

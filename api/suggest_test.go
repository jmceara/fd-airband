package api

import (
	"net/http"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// GET suggest: the airports near the position with their frequencies, the configured channels marked, the position
// taken from the query, else the configured station, else the host; without any, located is false.
func TestHTTP_Suggest(t *testing.T) {
	c := baseConfig()
	c.Channels = append(c.Channels, testChannel("gru", 132_750_000))
	r := newRig(t, rigOpts{initial: c, station: func() (float64, float64, bool) { return -21.1364, -47.7767, true }})

	var b suggestBody
	r.expect("GET", "suggest?lat=-23.4356&lon=-46.4731&km=30&max=5", nil, http.StatusOK).json(t, &b)
	if !b.Located || b.From != "query" || b.RadiusKm != 30 || b.Source != "OurAirports" || b.Date == "" || len(b.Airports) == 0 || len(b.Airports) > 5 {
		t.Fatalf("body %+v", b)
	}
	if len(b.Groups) == 0 || len(b.DefaultGroups) == 0 {
		t.Errorf("groups %v %v", b.Groups, b.DefaultGroups)
	}
	a := b.Airports[0]
	if a.Ident != "SBGR" || a.DistKm > 3 || a.Country != "BR" {
		t.Fatalf("nearest %+v", a)
	}
	var twr, gnd *suggestFreq
	for i, f := range a.Freqs {
		switch {
		case f.Group == "twr" && f.Hz == 132_750_000:
			twr = &a.Freqs[i]
		case f.Group == "gnd":
			gnd = &a.Freqs[i]
		}
	}
	if twr == nil || twr.Channel != "gru" || twr.MHz != "132.750" || twr.Spacing != "25k" {
		t.Errorf("tower %+v", twr)
	}
	if gnd == nil || gnd.Channel != "" {
		t.Errorf("ground %+v", gnd)
	}

	// no query: the host's station (Ribeirão Preto)
	b = suggestBody{}
	r.expect("GET", "suggest", nil, http.StatusOK).json(t, &b)
	if b.From != "host" || len(b.Airports) == 0 || b.Airports[0].Ident != "SBRP" || b.RadiusKm != 50 {
		t.Fatalf("host %+v", b)
	}

	// a configured station wins over the host's, with its radius
	if _, err := r.cfg.Update(func(c *config.Config) error {
		c.Station = &config.Station{Lat: -23.6261, Lon: -46.6564, RadiusKm: 20}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b = suggestBody{}
	r.expect("GET", "suggest", nil, http.StatusOK).json(t, &b)
	if b.From != "station" || b.Airports[0].Ident != "SBSP" || b.RadiusKm != 20 {
		t.Fatalf("station %+v", b)
	}
	for _, a := range b.Airports {
		if a.DistKm > 20 {
			t.Errorf("%s at %.1f km outside 20 km", a.Ident, a.DistKm)
		}
	}

	for _, bad := range []string{"suggest?lat=91&lon=0", "suggest?lat=x&lon=1", "suggest?lat=1", "suggest?km=0", "suggest?km=301", "suggest?max=0", "suggest?max=51"} {
		r.expect("GET", bad, nil, http.StatusBadRequest)
	}
}

func TestHTTP_SuggestWithoutPosition(t *testing.T) {
	r := newRig(t, rigOpts{})
	var b suggestBody
	r.expect("GET", "suggest", nil, http.StatusOK).json(t, &b)
	if b.Located || b.Airports == nil || len(b.Airports) != 0 || b.Source == "" {
		t.Fatalf("%+v", b)
	}
}

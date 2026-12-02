package api

import (
	"math"
	"net/http"
	"strconv"

	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/suggest"
)

// suggestBody is GET suggest: the airports near the station with their airband frequencies.
type suggestBody struct {
	Located       bool             `json:"located"`
	From          string           `json:"from,omitempty"` // "query", "station" (config) or "host"
	Lat           float64          `json:"lat,omitempty"`
	Lon           float64          `json:"lon,omitempty"`
	RadiusKm      float64          `json:"km,omitempty"`
	Source        string           `json:"source"`
	Date          string           `json:"date"`
	Groups        []string         `json:"groups"`
	DefaultGroups []string         `json:"default_groups"`
	Airports      []suggestAirport `json:"airports"`
}

type suggestAirport struct {
	Ident   string        `json:"ident"`
	Name    string        `json:"name"`
	Type    string        `json:"type"`
	Country string        `json:"country"`
	Lat     float64       `json:"lat"`
	Lon     float64       `json:"lon"`
	DistKm  float64       `json:"dist_km"`
	Freqs   []suggestFreq `json:"freqs"`
}

type suggestFreq struct {
	Kind    string `json:"kind"`
	Group   string `json:"group"`
	Label   string `json:"label,omitempty"`
	MHz     string `json:"mhz"`
	Hz      int64  `json:"freq_hz"`
	Spacing string `json:"spacing"`
	Channel string `json:"channel,omitempty"` // id of the configured channel already on this frequency
}

// getSuggest answers GET suggest?lat&lon&km&max. The position is the query's, else the configured station, else
// the host's station; without any, located is false and the list is empty (the interface asks for a position).
// The dataset is embedded and kept in memory after the first call.
func (h *Handler) getSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cfg := h.o.Config.Current()
	body := suggestBody{Groups: suggest.Groups(), DefaultGroups: suggest.DefaultGroups(), Airports: []suggestAirport{}}
	d, err := suggest.Default()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "dataset", err.Error())
		return
	}
	body.Source, body.Date = d.Source, d.Date

	lat, lon, from, ok, bad := h.suggestPosition(q.Get("lat"), q.Get("lon"), cfg)
	if bad {
		writeError(w, http.StatusBadRequest, "bad_position", "lat must be within -90..90 and lon within -180..180")
		return
	}
	km := 0.0
	if cfg.Station != nil {
		km = cfg.Station.RadiusKm
	}
	if s := q.Get("km"); s != "" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v <= 0 || v > suggest.MaxRadiusKm || math.IsNaN(v) {
			writeError(w, http.StatusBadRequest, "bad_km", "km must be within 1..300")
			return
		}
		km = v
	}
	if km <= 0 {
		km = suggest.DefaultRadiusKm
	}
	max := 0
	if s := q.Get("max"); s != "" {
		if max, err = strconv.Atoi(s); err != nil || max < 1 || max > suggest.MaxAirports {
			writeError(w, http.StatusBadRequest, "bad_max", "max must be within 1..50")
			return
		}
	}
	if !ok {
		writeJSON(w, http.StatusOK, body)
		return
	}
	body.Located, body.From, body.Lat, body.Lon, body.RadiusKm = true, from, lat, lon, km
	for _, a := range d.Near(lat, lon, km, max) {
		sa := suggestAirport{Ident: a.Ident, Name: a.Name, Type: a.Type, Country: a.Country, Lat: a.Lat, Lon: a.Lon,
			DistKm: math.Round(a.DistKm*10) / 10, Freqs: make([]suggestFreq, 0, len(a.Freqs))}
		for _, f := range a.Freqs {
			sa.Freqs = append(sa.Freqs, suggestFreq{Kind: f.Kind, Group: f.Group, Label: f.Label, MHz: f.MHz, Hz: f.Hz,
				Spacing: f.Spacing, Channel: channelOn(cfg, f.Hz)})
		}
		body.Airports = append(body.Airports, sa)
	}
	writeJSON(w, http.StatusOK, body)
}

// suggestPosition picks the centre of the query; bad is a malformed or out-of-range lat/lon in the query.
func (h *Handler) suggestPosition(qlat, qlon string, cfg *config.Config) (lat, lon float64, from string, ok, bad bool) {
	if qlat != "" || qlon != "" {
		la, e1 := strconv.ParseFloat(qlat, 64)
		lo, e2 := strconv.ParseFloat(qlon, 64)
		if e1 != nil || e2 != nil || la < -90 || la > 90 || lo < -180 || lo > 180 || math.IsNaN(la) || math.IsNaN(lo) {
			return 0, 0, "", false, true
		}
		return la, lo, "query", true, false
	}
	if st := cfg.Station; st != nil && (st.Lat != 0 || st.Lon != 0) {
		return st.Lat, st.Lon, "station", true, false
	}
	if h.o.Station != nil {
		if la, lo, has := h.o.Station(); has && (la != 0 || lo != 0) {
			return la, lo, "host", true, false
		}
	}
	return 0, 0, "", false, false
}

// channelOn is the id of the configured channel within 1 kHz of hz ("" = none).
func channelOn(cfg *config.Config, hz int64) string {
	for _, c := range cfg.Channels {
		if d := c.FreqHz - hz; d > -1000 && d < 1000 {
			return c.ID
		}
	}
	return ""
}

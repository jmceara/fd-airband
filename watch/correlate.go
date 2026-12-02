package watch

import (
	"math"
	"slices"
	"strings"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/activity"
	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// Aircraft is one aircraft position the host knows (ADS-B, MLAT…).
type Aircraft struct {
	Hex      string // ICAO 24-bit address
	Callsign string
	Lat, Lon float64
	AltFt    *int      // barometric or geometric altitude; nil = unknown
	Seen     time.Time // last position; zero = current
}

// AircraftSource is what the host supplies: a snapshot of the aircraft it
// tracks now. Called on the activity log's goroutine at every opening, so it
// must answer from memory and quickly.
type AircraftSource interface {
	Aircraft() []Aircraft
}

// StationSource is optionally implemented by an AircraftSource: the host's own
// position, used for channels without an area.
type StationSource interface {
	Station() (lat, lon float64, ok bool)
}

// AircraftFunc adapts a function to AircraftSource.
type AircraftFunc func() []Aircraft

// Aircraft calls f.
func (f AircraftFunc) Aircraft() []Aircraft { return f() }

// MaxAge drops positions older than this when a transmission opens.
const MaxAge = 60 * time.Second

// Correlator answers "which aircraft were near this channel" for the activity
// log (activity.LoggerOptions.Aircraft).
type Correlator struct {
	src AircraftSource
	cfg func() *config.Config
}

// NewCorrelator returns a correlator over src with the configuration in force
// from cfg; nil when src is nil (no aircraft source: the feature is absent).
func NewCorrelator(src AircraftSource, cfg func() *config.Config) *Correlator {
	if src == nil || cfg == nil {
		return nil
	}
	return &Correlator{src: src, cfg: cfg}
}

// Nearby lists the aircraft within the radius of channel's area at, lowest
// first, then nearest, at most activity.MaxAircraft. It returns nil when the
// correlation is off, the channel is unknown or has no position.
func (c *Correlator) Nearby(channel string, at time.Time) []activity.Aircraft {
	if c == nil {
		return nil
	}
	cfg := c.cfg()
	if cfg == nil || !cfg.Watch.AircraftOn() {
		return nil
	}
	i := slices.IndexFunc(cfg.Channels, func(ch config.Channel) bool { return ch.ID == channel })
	if i < 0 {
		return nil
	}
	lat, lon, radius, ok := c.area(cfg, cfg.Channels[i])
	if !ok {
		return nil
	}
	return Near(c.src.Aircraft(), lat, lon, radius, at)
}

// area is the channel's centre and radius: its own area, else the station.
func (c *Correlator) area(cfg *config.Config, ch config.Channel) (lat, lon, radius float64, ok bool) {
	radius = cfg.Watch.Radius()
	if a := ch.Area; a != nil && (a.Lat != 0 || a.Lon != 0) {
		if a.RadiusKm > 0 {
			radius = a.RadiusKm
		}
		return a.Lat, a.Lon, radius, true
	}
	if s, is := c.src.(StationSource); is {
		lat, lon, ok = s.Station()
		if ok && (lat != 0 || lon != 0) {
			return lat, lon, radius, true
		}
	}
	return 0, 0, 0, false
}

// Near filters list to the aircraft within radiusKm of (lat, lon) whose
// position is at most MaxAge older than at, sorted lowest first (unknown
// altitude last), then nearest, at most activity.MaxAircraft.
func Near(list []Aircraft, lat, lon, radiusKm float64, at time.Time) []activity.Aircraft {
	var out []activity.Aircraft
	for _, a := range list {
		if !a.Seen.IsZero() && !at.IsZero() && at.Sub(a.Seen) > MaxAge {
			continue
		}
		if math.IsNaN(a.Lat) || math.IsNaN(a.Lon) || (a.Lat == 0 && a.Lon == 0) {
			continue
		}
		d := DistanceKm(lat, lon, a.Lat, a.Lon)
		if d > radiusKm {
			continue
		}
		var alt *int
		if a.AltFt != nil {
			v := *a.AltFt
			alt = &v
		}
		out = append(out, activity.Aircraft{Hex: strings.ToUpper(strings.TrimSpace(a.Hex)),
			Callsign: strings.ToUpper(strings.TrimSpace(a.Callsign)), AltFt: alt, DistKm: math.Round(d*10) / 10})
	}
	slices.SortStableFunc(out, func(x, y activity.Aircraft) int {
		switch {
		case x.AltFt == nil && y.AltFt != nil:
			return 1
		case x.AltFt != nil && y.AltFt == nil:
			return -1
		case x.AltFt != nil && *x.AltFt != *y.AltFt:
			return *x.AltFt - *y.AltFt
		}
		switch {
		case x.DistKm < y.DistKm:
			return -1
		case x.DistKm > y.DistKm:
			return 1
		}
		return strings.Compare(x.Hex, y.Hex)
	})
	if len(out) > activity.MaxAircraft {
		out = out[:activity.MaxAircraft]
	}
	return out
}

// DistanceKm is the great-circle distance between two points (haversine on a
// sphere of the mean Earth radius, 6371.0088 km).
func DistanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0088
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(h)))
}

package suggest

import (
	"math"
	"sort"
)

// Limits of a query.
const (
	DefaultRadiusKm = 50
	MaxRadiusKm     = 300
	DefaultMax      = 15
	MaxAirports     = 50
)

// earthRadiusKm is the mean Earth radius (IUGG).
const earthRadiusKm = 6371.0088

// Nearby is an airport found by Near with its distance from the query point.
type Nearby struct {
	Airport
	DistKm float64
}

// DistanceKm is the great-circle (haversine) distance between two positions in
// decimal degrees.
func DistanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadiusKm * math.Asin(math.Min(1, math.Sqrt(a)))
}

// Near returns the airports within radiusKm of (lat, lon), nearest first, at
// most max (radius and max are clamped to the limits above; 0 = default).
// Heliports and balloon ports come only when nothing else is in range.
func (d *Dataset) Near(lat, lon, radiusKm float64, max int) []Nearby {
	if radiusKm <= 0 {
		radiusKm = DefaultRadiusKm
	}
	radiusKm = math.Min(radiusKm, MaxRadiusKm)
	if max <= 0 {
		max = DefaultMax
	}
	if max > MaxAirports {
		max = MaxAirports
	}
	// a cheap latitude band first: 1° of latitude is ~111 km everywhere
	band := radiusKm/111.0 + 0.01
	var out, minor []Nearby
	for _, a := range d.Airports {
		if math.Abs(a.Lat-lat) > band {
			continue
		}
		dist := DistanceKm(lat, lon, a.Lat, a.Lon)
		if dist > radiusKm {
			continue
		}
		n := Nearby{Airport: a, DistKm: dist}
		if a.Type == "heliport" || a.Type == "balloonport" {
			minor = append(minor, n)
		} else {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		out = minor
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DistKm != out[j].DistKm {
			return out[i].DistKm < out[j].DistKm
		}
		return out[i].Ident < out[j].Ident
	})
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// Find returns the airport with that ident.
func (d *Dataset) Find(ident string) (Airport, bool) {
	i := sort.Search(len(d.Airports), func(i int) bool { return d.Airports[i].Ident >= ident })
	if i < len(d.Airports) && d.Airports[i].Ident == ident {
		return d.Airports[i], true
	}
	return Airport{}, false
}

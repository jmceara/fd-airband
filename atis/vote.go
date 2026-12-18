package atis

import (
	"sort"
	"sync"
	"time"
)

const (
	// MaxReports is how many transcripts of one bulletin vote.
	MaxReports = 5
	// MaxAge is how old a transcript may be and still vote.
	MaxAge = 2 * time.Hour
)

// Field is one voted value with the share of the transcripts that carry it.
type Field struct {
	Value      string  `json:"value"`
	Confidence float64 `json:"confidence"` // transcripts with this value / transcripts that found this field, 0..1
	Votes      int     `json:"votes"`
	Of         int     `json:"of"`
}

// Bulletin is the voted result for one airport's ATIS channel.
type Bulletin struct {
	Airport  string           `json:"airport"`
	Channel  string           `json:"channel"`
	Reports  int              `json:"reports"` // transcripts voting
	Updated  time.Time        `json:"updated"`
	Fields   map[string]Field `json:"fields"`
	Complete bool             `json:"complete"` // letter, runway and QNH all found
}

type vote struct {
	r  Report
	at time.Time
}

// Voter keeps the latest transcripts of one channel. A transcript with a different information letter starts a
// new bulletin: the earlier ones stop voting.
type Voter struct {
	airport, channel string
	mu               sync.Mutex
	votes            []vote
}

// NewVoter returns the voter of one channel.
func NewVoter(airport, channel string) *Voter { return &Voter{airport: airport, channel: channel} }

// Add records one transcript. A transcript where nothing was found is ignored.
func (v *Voter) Add(r Report, at time.Time) {
	if r.Fields == 0 {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if n := len(v.votes); n > 0 && r.Letter != "" {
		if last := v.lastLetter(); last != "" && last != r.Letter {
			v.votes = v.votes[:0]
		}
	}
	v.votes = append(v.votes, vote{r, at})
	if len(v.votes) > MaxReports {
		v.votes = v.votes[len(v.votes)-MaxReports:]
	}
}

func (v *Voter) lastLetter() string {
	for i := len(v.votes) - 1; i >= 0; i-- {
		if l := v.votes[i].r.Letter; l != "" {
			return l
		}
	}
	return ""
}

// Result returns the voted bulletin as of now (nil when no transcript is recent enough).
func (v *Voter) Result(now time.Time) *Bulletin {
	v.mu.Lock()
	defer v.mu.Unlock()
	var rs []vote
	for _, x := range v.votes {
		if now.Sub(x.at) <= MaxAge {
			rs = append(rs, x)
		}
	}
	if len(rs) == 0 {
		return nil
	}
	b := &Bulletin{Airport: v.airport, Channel: v.channel, Reports: len(rs), Fields: map[string]Field{}}
	get := map[string]func(Report) string{
		"letter": func(r Report) string { return r.Letter }, "time_z": func(r Report) string { return r.TimeZ },
		"runway": func(r Report) string { return r.Runway }, "wind_dir": func(r Report) string { return r.WindDir },
		"wind_speed": func(r Report) string { return r.WindSpeed }, "visibility": func(r Report) string { return r.Visibility },
		"qnh": func(r Report) string { return r.QNH }, "temperature": func(r Report) string { return r.Temperature },
		"dew_point": func(r Report) string { return r.DewPoint },
	}
	for name, f := range get {
		tally := map[string]int{}
		of := 0
		for _, x := range rs {
			if val := f(x.r); val != "" {
				tally[val]++
				of++
			}
		}
		if of == 0 {
			continue
		}
		vals := make([]string, 0, len(tally))
		for val := range tally {
			vals = append(vals, val)
		}
		sort.Slice(vals, func(i, j int) bool {
			if tally[vals[i]] != tally[vals[j]] {
				return tally[vals[i]] > tally[vals[j]]
			}
			return vals[i] < vals[j]
		})
		best := vals[0]
		b.Fields[name] = Field{Value: best, Confidence: float64(tally[best]) / float64(of), Votes: tally[best], Of: of}
	}
	for _, x := range rs {
		if x.at.After(b.Updated) {
			b.Updated = x.at
		}
	}
	_, l := b.Fields["letter"]
	_, rw := b.Fields["runway"]
	_, q := b.Fields["qnh"]
	b.Complete = l && rw && q
	return b
}

// Hub holds the voters of every ATIS channel; it is what the host feeds from the transcription hook and the API reads.
type Hub struct {
	mu     sync.Mutex
	voters map[string]*Voter // by channel id
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{voters: map[string]*Voter{}} }

// Observe parses a transcript of channel (tagged with airport) and lets it vote.
func (h *Hub) Observe(channel, airport, text string, at time.Time) {
	h.mu.Lock()
	v := h.voters[channel]
	if v == nil || v.airport != airport {
		v = NewVoter(airport, channel)
		h.voters[channel] = v
	}
	h.mu.Unlock()
	v.Add(Parse(text), at)
}

// Snapshot returns the current bulletins, ordered by airport then channel.
func (h *Hub) Snapshot(now time.Time) []Bulletin {
	h.mu.Lock()
	vs := make([]*Voter, 0, len(h.voters))
	for _, v := range h.voters {
		vs = append(vs, v)
	}
	h.mu.Unlock()
	out := []Bulletin{}
	for _, v := range vs {
		if b := v.Result(now); b != nil {
			out = append(out, *b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Airport != out[j].Airport {
			return out[i].Airport < out[j].Airport
		}
		return out[i].Channel < out[j].Channel
	})
	return out
}

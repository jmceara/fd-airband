package api

import (
	"math"
	"net/http"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/engine"
	"git.jonis.com.br/jmaurin/fd-airband/planner"
	"git.jonis.com.br/jmaurin/fd-airband/watch"
)

// eventsQueue is the engine event buffer per client; a client that falls
// behind loses events (counted by the engine), never slows the receiver.
const eventsQueue = 256

// Events frames, JSON text messages:
//
//	{"t":"lvl","dev":"rtl0","ts":…,"ch":{"twr":[-62.5,14.2,1]}}   dBFS, SNR dB, open — ≤ 10 Hz per dongle
//	{"t":"sq","ch":"twr","dev":"rtl0","open":true,"ts":…,"lvl":…,"snr":…}
//	{"t":"sq","ch":"twr","open":false,"ts":…,"dur_ms":…,"short":false,"cut":false}
//	{"t":"stuck","ch":"twr","dev":"rtl0","ts":…,"thr":…}
//	{"t":"plan","plan":{…}}   (also sent once on connect)
//	{"t":"dev","dev":"rtl0","state":"failed","err":"…","ts":…}
//	{"t":"gain","dev":"rtl0","ts":…,"db":28.0,"why":"clip"}   smart gain stepped ("clip" down, "floor" up, "ceiling" back down: the step up bought nothing)
//	{"t":"ppm","dev":"rtl0","ts":…,"ppm":3,"drift":0.01}      drift tracking moved the correction in force
//	{"t":"emg","ch":"emg","dev":"rtl0","freq":121500000,"open":true,"ts":…,"lvl":…,"snr":…}   emergency watch channel
//	{"t":"emg","ch":"emg","freq":121500000,"open":false,"ts":…,"dur_ms":…,"short":false,"cut":false}
//	{"t":"div","ch":"twr","dev":"rtl1","ts":…,"lvl":…,"snr":…}   a diversity channel now heard through dongle rtl1
//	{"t":"kw","ch":"twr","id":123,"ts":…,"label":"Tower","words":["mayday"],"text":"…","conf":0.81}   a transcript contains one of the alert words (ts = when the transmission began; id = the activity row)
//	{"t":"rf","dev":"rtl0","ts":…,"state":"rise","db":8.1,"lvl":-62.0}           RF health: the dongle's floor rose 8.1 dB
//	{"t":"rf","ch":"twr","dev":"rtl0","ts":…,"state":"ok","db":1.0,"lvl":-70.2}  a channel's floor is back ("reset": history restarted)
//
// A close of a channel with voice-activity detection that heard no voice has "short":true and "novoice":true.
//
// ts is Unix milliseconds. The level lease (engine.WatchLevels) is held only
// while the socket is open.
type eventFrame struct {
	T       string        `json:"t"`
	Ch      any           `json:"ch,omitempty"`
	Dev     string        `json:"dev,omitempty"`
	TS      int64         `json:"ts,omitempty"`
	Open    *bool         `json:"open,omitempty"`
	Lvl     *float64      `json:"lvl,omitempty"`
	SNR     *float64      `json:"snr,omitempty"`
	DurMs   *int64        `json:"dur_ms,omitempty"`
	Short   bool          `json:"short,omitempty"`
	NoVoice bool          `json:"novoice,omitempty"`
	Cut     bool          `json:"cut,omitempty"`
	Thr     *float64      `json:"thr,omitempty"`
	State   string        `json:"state,omitempty"`
	DB      *float64      `json:"db,omitempty"`
	Why     string        `json:"why,omitempty"`
	PPM     *int          `json:"ppm,omitempty"`
	Drift   *float64      `json:"drift,omitempty"`
	Freq    int64         `json:"freq,omitempty"`
	Err     string        `json:"err,omitempty"`
	Plan    *planner.Plan `json:"plan,omitempty"`
	ID      int64         `json:"id,omitempty"`
	Label   string        `json:"label,omitempty"`
	Words   []string      `json:"words,omitempty"`
	Text    string        `json:"text,omitempty"`
	Conf    *float64      `json:"conf,omitempty"`
}

// KeywordFeed publishes the keyword alerts (watch.Keywords).
type KeywordFeed interface {
	Subscribe(n int) (<-chan watch.KeywordAlert, func())
}

func keywordFrame(a watch.KeywordAlert) eventFrame {
	return eventFrame{T: "kw", Ch: a.Channel, TS: ts(a.Start), ID: a.ID, Label: a.Label, Words: a.Words, Text: a.Text,
		Conf: ptr(math.Round(a.Confidence*100) / 100)}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func ptr[T any](v T) *T { return &v }

func ts(t time.Time) int64 {
	if t.IsZero() {
		return time.Now().UnixMilli()
	}
	return t.UnixMilli()
}

// eventToFrame maps an engine event; ok false for kinds the UI does not get.
func eventToFrame(ev engine.Event) (eventFrame, bool) {
	switch ev.Kind {
	case engine.EventSquelch, engine.EventEmergency:
		f := eventFrame{T: "sq", Ch: ev.Channel, Dev: ev.Device, TS: ts(ev.Time), Open: ptr(ev.Open)}
		if ev.Kind == engine.EventEmergency {
			f.T, f.Freq = "emg", ev.FreqHz
		}
		if ev.Open {
			f.Lvl, f.SNR = ptr(round1(ev.LevelDB)), ptr(round1(ev.SNRDB))
		} else {
			f.DurMs, f.Short, f.Cut, f.NoVoice = ptr(ev.Duration.Milliseconds()), ev.Short, ev.Cut, ev.NoVoice
		}
		return f, true
	case engine.EventStuck:
		return eventFrame{T: "stuck", Ch: ev.Channel, Dev: ev.Device, TS: ts(ev.Time), Thr: ptr(round1(ev.ValueDB))}, true
	case engine.EventPlan:
		if ev.Plan == nil {
			return eventFrame{}, false
		}
		return eventFrame{T: "plan", Plan: ev.Plan}, true
	case engine.EventDevice:
		return eventFrame{T: "dev", Dev: ev.Device, TS: ts(ev.Time), State: ev.State, Err: ev.Err}, true
	case engine.EventGain:
		return eventFrame{T: "gain", Dev: ev.Device, TS: ts(ev.Time), DB: ptr(round1(ev.ValueDB)), Why: ev.State}, true
	case engine.EventBranch:
		return eventFrame{T: "div", Ch: ev.Channel, Dev: ev.Device, TS: ts(ev.Time), Lvl: ptr(round1(ev.LevelDB)),
			SNR: ptr(round1(ev.SNRDB))}, true
	case engine.EventRFHealth:
		f := eventFrame{T: "rf", Dev: ev.Device, TS: ts(ev.Time), State: ev.State, DB: ptr(round1(ev.ValueDB)),
			Lvl: ptr(round1(ev.LevelDB))}
		if ev.Channel != "" {
			f.Ch = ev.Channel
		}
		return f, true
	case engine.EventPPM:
		return eventFrame{T: "ppm", Dev: ev.Device, TS: ts(ev.Time), PPM: ptr(ev.PPM), Drift: ptr(math.Round(ev.ValueDB*100) / 100)}, true
	}
	return eventFrame{}, false
}

func levelsToFrame(lf engine.LevelFrame) eventFrame {
	ch := make(map[string][3]float64, len(lf.Channels))
	for _, c := range lf.Channels {
		open := 0.0
		if c.Open {
			open = 1
		}
		ch[c.ID] = [3]float64{round1(c.LevelDB), round1(c.SNRDB), open}
	}
	return eventFrame{T: "lvl", Dev: lf.Device, TS: ts(lf.At), Ch: ch}
}

// wsEvents streams squelch, level, stuck-carrier, plan and device events.
func (h *Handler) wsEvents(w http.ResponseWriter, r *http.Request) {
	h.serveWS(w, r, func(ws *wsConn) error {
		evs, unsub := h.o.Engine.Subscribe(eventsQueue)
		defer unsub()
		lv := h.o.Engine.WatchLevels()
		defer lv.Close()
		var kws <-chan watch.KeywordAlert
		if h.o.Keywords != nil {
			var unKw func()
			kws, unKw = h.o.Keywords.Subscribe(16)
			defer unKw()
		}
		plan := h.o.Engine.Plan()
		if err := ws.writeJSON(eventFrame{T: "plan", Plan: &plan}); err != nil {
			return err
		}
		for {
			select {
			case <-ws.ctx.Done():
				return nil
			case <-ws.ping.C:
				if err := ws.sendPing(); err != nil {
					return err
				}
			case <-ws.in: // nothing to configure yet
			case ev := <-evs:
				if f, ok := eventToFrame(ev); ok {
					if err := ws.writeJSON(f); err != nil {
						return err
					}
				}
			case a := <-kws: // nil channel when there is no feed: never ready
				if err := ws.writeJSON(keywordFrame(a)); err != nil {
					return err
				}
			case lf := <-lv.C():
				if err := ws.writeJSON(levelsToFrame(lf)); err != nil {
					return err
				}
			}
		}
	})
}

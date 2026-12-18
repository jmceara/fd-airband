package atis

import (
	"testing"
	"time"
)

const enATIS = "Guarulhos information Bravo, time one four five zero zulu. Wind two seven zero degrees one five knots, " +
	"visibility one zero kilometers. Runway two seven left in use. Temperature two eight, dew point one niner. " +
	"QNH one zero one three. Advise you have information Bravo."

const ptATIS = "Aeroporto de Congonhas, informação Charlie, hora um três três zero zulu. Vento dois cinco zero graus " +
	"um dois nós. Visibilidade nove nove nove nove. Pista um dois direita em uso. Temperatura dois seis, ponto de orvalho " +
	"um oito. QNH um zero dois um. Confirme a informação Charlie."

func TestParse_English(t *testing.T) {
	r := Parse(enATIS)
	want := Report{Letter: "B", TimeZ: "1450", Runway: "27L", WindDir: "270", WindSpeed: "15", Visibility: "10",
		QNH: "1013", QNHUnit: "hpa", Temperature: "28", DewPoint: "19"}
	r.Fields = 0
	if r != want {
		t.Errorf("got %+v\nwant %+v", r, want)
	}
}

func TestParse_Portuguese(t *testing.T) {
	r := Parse(ptATIS)
	if r.Letter != "C" || r.TimeZ != "1330" || r.Runway != "12R" || r.WindDir != "250" || r.WindSpeed != "12" ||
		r.Visibility != "9999" || r.QNH != "1021" || r.Temperature != "26" || r.DewPoint != "18" {
		t.Errorf("got %+v", r)
	}
}

func TestParse_DigitsAndNegativeTemperature(t *testing.T) {
	r := Parse("information Zulu 0600 zulu runway 09 wind calm temperature minus 3 dewpoint minus 5 altimeter 2992")
	if r.Letter != "Z" || r.TimeZ != "0600" || r.Runway != "09" || r.WindDir != "calm" || r.Temperature != "-3" ||
		r.DewPoint != "-5" || r.QNH != "2992" || r.QNHUnit != "inhg" {
		t.Errorf("got %+v", r)
	}
}

func TestParse_RadiotelephonyDigits(t *testing.T) {
	r := Parse("QNH tree fife niner fife and wind tree six zero degrees fife knots runway tree tree")
	if r.Runway != "33" || r.WindDir != "360" || r.WindSpeed != "5" {
		t.Errorf("got %+v", r)
	}
	if got := Parse("qnh niner niner fife tree").QNH; got != "9953" {
		t.Errorf("qnh %q", got)
	}
}

func TestParse_NoiseGivesNothing(t *testing.T) {
	if r := Parse("tower good afternoon cleared to land runway"); r.Fields != 0 {
		t.Errorf("got %+v", r)
	}
	if r := Parse(""); r.Fields != 0 {
		t.Errorf("empty: %+v", r)
	}
}

func TestVoter_MajorityPerFieldAndLetterChange(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	v := NewVoter("SBGR", "atis")
	bad := Parse("information Bravo runway two seven left qnh one zero one eight") // one misheard digit
	v.Add(Parse(enATIS), now)
	v.Add(Parse(enATIS), now.Add(time.Minute))
	v.Add(bad, now.Add(2*time.Minute))
	b := v.Result(now.Add(3 * time.Minute))
	if b == nil || b.Reports != 3 {
		t.Fatalf("bulletin %+v", b)
	}
	if f := b.Fields["qnh"]; f.Value != "1013" || f.Votes != 2 || f.Of != 3 {
		t.Errorf("qnh %+v", f)
	}
	if f := b.Fields["letter"]; f.Value != "B" || f.Confidence != 1 {
		t.Errorf("letter %+v", f)
	}
	if !b.Complete {
		t.Error("letter, runway and qnh found: complete")
	}
	v.Add(Parse(ptATIS), now.Add(10*time.Minute)) // letter C: a new bulletin
	b = v.Result(now.Add(11 * time.Minute))
	if b.Reports != 1 || b.Fields["letter"].Value != "C" || b.Fields["qnh"].Value != "1021" {
		t.Errorf("after the letter change: %+v", b)
	}
}

func TestVoter_OldReportsStopVoting(t *testing.T) {
	now := time.Now()
	v := NewVoter("SBGR", "atis")
	v.Add(Parse(enATIS), now.Add(-3*time.Hour))
	if b := v.Result(now); b != nil {
		t.Errorf("a 3 h old transcript still votes: %+v", b)
	}
}

func TestHub_Snapshot(t *testing.T) {
	h := NewHub()
	now := time.Now()
	h.Observe("atis-b", "SBSP", ptATIS, now)
	h.Observe("atis-a", "SBGR", enATIS, now)
	h.Observe("atis-a", "SBGR", "no atis in this one", now)
	s := h.Snapshot(now)
	if len(s) != 2 || s[0].Airport != "SBGR" || s[1].Airport != "SBSP" || s[0].Reports != 1 {
		t.Errorf("snapshot %+v", s)
	}
}

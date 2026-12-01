package api

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"git.jonis.com.br/jmaurin/fd-airband/audio"
	"git.jonis.com.br/jmaurin/fd-airband/config"
	"git.jonis.com.br/jmaurin/fd-airband/output"
)

const importConf = `
devices: ({ type = "rtlsdr"; serial = "77"; gain = 30;
  channels: (
    { freq = 118.05; label = "Tower"; outputs: ( { type = "mixer"; name = "both"; balance = -0.5; },
                                                 { type = "icecast"; server = "ice.example"; mountpoint = "twr"; password = "pw"; } ); },
    { freq = 121.9; label = "Ground"; ctcss = 100.0; outputs: ( { type = "mixer"; name = "both"; balance = 0.5; } ); }
  ); });
mixers: { both: { outputs: ( { type = "udp_stream"; dest_address = "192.0.2.5"; dest_port = 7000; } ); }; };
`

func (r *rig) postText(path, body string) resp {
	r.t.Helper()
	res, err := r.client.Post(r.srv.URL+Prefix+path, "text/plain; charset=utf-8", strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return resp{code: res.StatusCode, ct: res.Header.Get("Content-Type"), body: data, hdr: res.Header}
}

// POST import/rtl-airband: a dry run shows the result and what did not map
// without saving; apply saves it (secrets stay write-only); importing the
// same file again finds nothing new (409); bad input is 400/415.
func TestHTTP_ImportRTLAirband(t *testing.T) {
	r := newRig(t, rigOpts{})
	var dry importReply
	r.expect("POST", "import/rtl-airband", importRequest{Conf: importConf}, http.StatusOK).json(t, &dry)
	if dry.Applied || !slices.Equal(dry.Report.Channels, []string{"tower", "ground"}) ||
		!slices.Equal(dry.Report.Mixers, []string{"both"}) || len(dry.Report.Outputs) != 2 || len(dry.Report.Devices) != 1 {
		t.Fatalf("dry run %+v", dry.Report)
	}
	if !slices.ContainsFunc(dry.Report.Notes, func(n config.ImportNote) bool { return strings.Contains(n.Path, "ctcss") }) {
		t.Fatalf("no ctcss note: %+v", dry.Report.Notes)
	}
	if len(r.cfg.Current().Channels) != 0 {
		t.Fatal("dry run changed the configuration")
	}
	for _, o := range dry.Config.Outputs {
		if o.Icecast != nil && o.Icecast.Password != "" {
			t.Fatal("password in the reply")
		}
	}

	var applied importReply
	got := r.postText("import/rtl-airband?apply=true", importConf)
	if got.code != http.StatusOK || !strings.HasPrefix(got.ct, "application/json") {
		t.Fatalf("apply: %d %s", got.code, got.body)
	}
	got.json(t, &applied)
	cur := r.cfg.Current()
	if !applied.Applied || len(cur.Channels) != 2 || len(cur.Mixers) != 1 || len(cur.Outputs) != 2 ||
		cur.Outputs[0].Icecast == nil || cur.Outputs[0].Icecast.Password != "pw" {
		t.Fatalf("applied config %+v", cur)
	}
	if st := statusOf(t, r, "udp-7000"); !slices.Equal(st.Sources, []string{"mix:both"}) {
		t.Fatalf("udp output %+v", st)
	}

	r.expect("POST", "import/rtl-airband", importRequest{Conf: importConf, Apply: true}, http.StatusConflict)
	r.expect("POST", "import/rtl-airband", importRequest{Conf: "devices = ( { type = "}, http.StatusBadRequest)
	r.expect("POST", "import/rtl-airband", importRequest{}, http.StatusBadRequest)
	if res, err := r.client.Post(r.srv.URL+Prefix+"import/rtl-airband", "application/x-www-form-urlencoded",
		strings.NewReader("conf=x")); err != nil || res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form post: %v %v", err, res)
	} else {
		res.Body.Close()
	}
}

func statusOf(t *testing.T, r *rig, id string) output.Status {
	t.Helper()
	for _, s := range r.router.Status() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no output %q", id)
	return output.Status{}
}

// A mixer is heard live as "mix:<id>": the subscription accepts it and its
// frames (the mono downmix of the mixed channels) carry the 1 kHz tone.
func TestWS_LiveMixer(t *testing.T) {
	init := config.Default()
	init.Mixers = []config.Mixer{{ID: "both", Inputs: []config.MixerInput{{Ch: "twr", Pan: -1}, {Ch: "gnd", Pan: 1}}}}
	r := newRig(t, rigOpts{iq: writeIQ(t), initial: init})
	au := r.dial("ws/audio")
	if err := au.WriteJSON(subRequest{Sub: []string{"mix:both", "mix:nope"}}); err != nil {
		t.Fatal(err)
	}
	_ = au.SetReadDeadline(time.Now().Add(30 * time.Second))
	var reply subReply
	if _, msg, err := au.ReadMessage(); err != nil || json.Unmarshal(msg, &reply) != nil {
		t.Fatalf("sub reply: %v %s", err, msg)
	}
	idx, ok := reply.Ch["mix:both"]
	if !ok || !slices.Equal(reply.Unknown, []string{"mix:nope"}) {
		t.Fatalf("reply %+v", reply)
	}
	for {
		typ, msg, err := au.ReadMessage()
		if err != nil {
			t.Fatalf("no loud mixer frame: %v", err)
		}
		if typ != websocket.BinaryMessage || len(msg) <= output.LiveHeaderLen || uint16(msg[2])|uint16(msg[3])<<8 != idx {
			continue
		}
		pcm := decodeFrame(t, msg)
		if rms(pcm) > 500 && tonePower(pcm, 1000, 8000) > 0.5 {
			return
		}
	}
}

// decodeFrame decodes one ADPCM frame on its own.
func decodeFrame(t *testing.T, f []byte) []int16 {
	t.Helper()
	if f[1] != output.CodecADPCM {
		t.Fatalf("codec %d", f[1])
	}
	var d audio.ADPCMDecoder
	d.SetState(audio.ADPCMState{Predictor: int16(binary.LittleEndian.Uint16(f[12:])), Index: f[14]})
	return d.Decode(nil, f[output.LiveHeaderLen:], 2*(len(f)-output.LiveHeaderLen))
}

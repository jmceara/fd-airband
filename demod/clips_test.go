package demod

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"git.jonis.com.br/jmaurin/fd-airband/squelch"
	"git.jonis.com.br/jmaurin/fd-airband/vad"
)

// TestClips_VADReplay replays recorded channel IQ snippets (.cs16, 16 kHz) through the real voice chain and the
// voice-activity detector, the way the engine drives them, and logs what each opening measured. It is a measurement
// tool: it needs FD_VAD_CLIPS (a folder of snippets) and skips otherwise. FD_VAD_MINMS sets the detector's minimum audio.
func TestClips_VADReplay(t *testing.T) {
	dir := os.Getenv("FD_VAD_CLIPS")
	if dir == "" {
		t.Skip("FD_VAD_CLIPS not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.cs16"))
	sort.Strings(files)
	minMs := 0
	if v := os.Getenv("FD_VAD_MINMS"); v != "" {
		fmt.Sscan(v, &minMs)
	}
	prime := 0
	if v := os.Getenv("FD_VAD_PRIME"); v != "" {
		fmt.Sscan(v, &prime)
	}
	const rate, block = 16000, 320
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		iq := make([]complex64, len(raw)/4)
		for i := range iq {
			re := int16(binary.LittleEndian.Uint16(raw[4*i:]))
			im := int16(binary.LittleEndian.Uint16(raw[4*i+2:]))
			iq[i] = complex(float32(re)/32768, float32(im)/32768)
		}
		chain, err := NewChain(Config{InputRate: rate, AudioRate: 8000, Mode: ModeAM, Squelch: squelch.Config{Mode: squelch.Auto}})
		if err != nil {
			t.Fatal(err)
		}
		det := vad.New(8000)
		det.SetMinAudio(minMs)
		if v := os.Getenv("FD_VAD_SHORTMS"); v != "" {
			ms := 0
			fmt.Sscan(v, &ms)
			det.SetShortOpen(ms)
		}
		out := make([]float32, chain.OutputsFor(block)+64)
		var lv []float64
		run := func(x []complex64, record bool) (res string) {
			for i := 0; i+block <= len(x); i += block {
				k := chain.Process(out, x[i:i+block])
				sq := chain.Squelch()
				evs := sq.Events(nil)
				det.Feed(out[:k])
				for _, ev := range evs {
					switch ev.Kind {
					case squelch.EventOpen:
						res += fmt.Sprintf(" [open@%.2fs]", ev.At.Seconds())
						det.Start()
						lv = lv[:0]
					case squelch.EventClose:
						o, n, l, j := det.Counts()
						voice := det.Stop()
						res += fmt.Sprintf(" [close dur=%v short=%v open=%d judged=%d loud=%d jumps=%d voice=%v]", ev.Duration.Round(time.Millisecond), ev.Short, o, n, l, j, voice)
					}
				}
			}
			return res
		}
		pre := iq[:rate*3/2]
		for i := 0; i < prime; i++ { // the live squelch had learned the noise floor: replay the pre-opening noise first
			run(pre, false)
		}
		res := run(iq, true)
		if det.Active() {
			o, n, l, j := det.Counts()
			res += fmt.Sprintf(" [still open open=%d judged=%d loud=%d jumps=%d voice=%v]", o, n, l, j, det.Stop())
		}
		t.Logf("%s:%s", filepath.Base(f), res)
	}
}

package web

import (
	"strings"
	"testing"
)

// Levels of the spectrum and the waterfall: automatic by default (the band's floor), manual from the
// configuration's display section; the sliders beside the plots appear only in manual mode, move the scale and
// the colours, and the change is written to the configuration (not to the browser) a second after the last move.
func levelsScript() string {
	head := bandPanelsScript[:strings.Index(bandPanelsScript, "const A = 118000000")]
	return head + `
const out = {};
const step = () => { now += 16; SP.step(now); };
const puts = [], timers = [];
let cfg = { version: 1, display: { levels: "manual", spectrum_top_db: -30, spectrum_range_db: 80, waterfall_min_db: -110, waterfall_max_db: -70 } };
win.AB.config = { get: () => Promise.resolve(JSON.parse(JSON.stringify(cfg))),
  update: fn => Promise.resolve(JSON.parse(JSON.stringify(cfg))).then(c => { if (fn(c) === false) return c; puts.push(c.display); cfg = c; return c; }) };
let levelsHook = null;
app.onStatus = fn => { levelsHook = fn; };
win.setTimeout = fn => { timers.push(fn); return timers.length; };
win.clearTimeout = () => {};
vm.runInContext(fs.readFileSync(path.join(root, "js", "levels.js"), "utf8"), win);
const L = win.AB.levels;
(async () => {
  // automatic before the configuration is read: a scanning band draws with its own floor (frames say -100 dB)
  statusHook({ engine: { devices: [{ id: "d1", state: "running", mode: "fixed", centre_hz: 118000000, sample_rate: 2048000 }], channels: [] } });
  SP.feed(buf(118000000, 30, 1));
  step();
  const P = SP.panels()[0];
  out.auto = [SP.manual(), W.levelControl(), P.lvl.spec.hidden, P.lvl.wf.hidden, W.autoLevels(P.key).wf, W.autoLevels(P.key).spec];
  SP.setScale({ referenceDb: 0, rangeDb: 50 });            // ignored in automatic mode
  out.autoIgnores = [SP.scale(), timers.length];

  // the first status reads the configuration: manual, and the sliders show its values
  levelsHook({});
  await new Promise(r => setImmediate(r));
  out.manual = [SP.manual(), W.levelControl(), SP.scale(), W.range(), P.lvl.spec.hidden, P.lvl.top.value, P.lvl.max.value, P.lvl.min.value, puts.length];

  // a slider moves the scale; the waterfall sliders keep 10 dB apart; one write after the last move
  P.lvl.top.value = "-20"; P.lvl.top.fire("input");
  P.lvl.max.value = "-115"; P.lvl.max.fire("input");
  out.moved = [SP.scale(), W.range(), timers.length > 0, puts.length];
  await timers[timers.length - 1]();
  out.written = puts[puts.length - 1];

  // the Settings switch back to automatic is written at once; the sliders hide
  await L.setManual(false);
  out.off = [SP.manual(), W.levelControl(), P.lvl.spec.hidden, puts[puts.length - 1].levels];
  console.log(JSON.stringify(out));
})();
`
}

func TestLevelsAutoManualAndSavedInConfig(t *testing.T) {
	got := runNode(t, levelsScript())
	expect(t, got, map[string]any{
		"auto":        []any{false, false, true, true, map[string]any{"minDb": -106, "maxDb": -64}, map[string]any{"referenceDb": -20, "rangeDb": 100}},
		"autoIgnores": []any{map[string]any{"referenceDb": -15, "rangeDb": 90}, 0},
		"manual": []any{true, true, map[string]any{"referenceDb": -30, "rangeDb": 80}, map[string]any{"minDb": -110, "maxDb": -70},
			false, "-30", "-70", "-110", 0},
		"moved":   []any{map[string]any{"referenceDb": -20, "rangeDb": 80}, map[string]any{"minDb": -125, "maxDb": -115}, true, 0},
		"written": map[string]any{"levels": "manual", "spectrum_top_db": -20, "spectrum_range_db": 80, "waterfall_min_db": -125, "waterfall_max_db": -115},
		"off":     []any{false, false, true, "auto"},
	})
}

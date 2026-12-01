/* Airband UI: the small Alpine components that only hold local view state.
 *
 *   abSpecBar    the Advanced bar over the spectrum: palette, smoothing, zoom, peak hold. The state of each control lives
 *                here; the work is done by AB.waterfall / AB.spectrum, which also remember the choice per browser.
 *   abWfRange    the optional "Waterfall level" bar under the waterfall (minimum and maximum dB, Restore default). It is shown only
 *                while the Settings switch is on (AB.waterfall.levelControl); the document event "ab:wf-level" keeps it in step.
 *
 * The shell (tabs, theme, Advanced, login, status pill) is the "app" store in app.js; the channel cards, the Channels tab
 * and the listening bar are in channels.js.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});

  g.document.addEventListener("alpine:init", function () {
    g.Alpine.data("abSpecBar", function () {
      return {
        palette: "receiver", smooth: "medium", zoom: 1, peak: false,
        init: function () {
          // spectrum.js and waterfall.js have already restored the saved choices: show them
          if (AB.waterfall) this.palette = AB.waterfall.palette();
          if (AB.spectrum) { this.smooth = AB.spectrum.smoothing() || "medium"; this.peak = AB.spectrum.peak(); this.zoom = AB.spectrum.zoom(); }
        },
        setPalette: function () { AB.waterfall.setPalette(this.palette); },
        setSmooth: function () { AB.spectrum.setSmoothing(this.smooth); },
        setZoom: function (n) { this.zoom = n; AB.spectrum.setZoom(n); },
        togglePeak: function () { AB.spectrum.setPeak(!this.peak); }
      };
    });
    g.Alpine.data("abWfRange", function () {
      return {
        on: false, min: -95, max: -45, err: "",
        init: function () { this.sync(); },
        sync: function () {
          var w = AB.waterfall;
          if (!w) return;
          var r = w.range();
          this.on = w.levelControl();
          this.min = r.minDb;
          this.max = r.maxDb;
          this.err = "";
        },
        // apply writes the two numbers; a pair closer than 10 dB (or not numbers) is refused and the bar goes back to what is drawn
        apply: function () {
          var lo = Number(this.min), hi = Number(this.max);
          if (this.min === "" || this.max === "" || !isFinite(lo) || !isFinite(hi) || hi - lo < 10) {
            this.sync();
            this.err = AB.t("wf.err");
            return;
          }
          lo = Math.max(-160, Math.min(0, Math.round(lo)));
          hi = Math.max(-160, Math.min(0, Math.round(hi)));
          this.err = AB.waterfall.setRange(lo, hi) ? "" : AB.t("wf.err");
          if (!this.err) { this.min = lo; this.max = hi; }
        },
        reset: function () { AB.waterfall.resetRange(); this.sync(); }
      };
    });
  });
})(window);

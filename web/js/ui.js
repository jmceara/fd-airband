/* Airband UI: the small Alpine components that only hold local view state.
 *
 *   abSpecBar    the Advanced bar over the spectrum: palette, smoothing, zoom, peak hold. The state of each control lives
 *                here; the work is done by AB.waterfall / AB.spectrum, which also remember the choice per browser.
 *   abWfRange    the optional "Waterfall level" bar under the waterfall (minimum and maximum dB, Restore default). It is shown only
 *                while the Settings switch is on (AB.waterfall.levelControl); the document event "ab:wf-level" keeps it in step.
 *   abCalib      the "Calibrate on a known carrier" bar under the waterfall. The document event "ab:calibrate" opens it, from the
 *                spectrum's right-click menu ({dev, hz, nominal}: the carrier under the pointer) or a dongle card ({dev}).
 *                Measure posts calibrate/ppm (about one second of the dongle's stream); "Use this correction" writes the
 *                suggested ppm into the dongle's configuration with AB.config.update.
 *
 *   AB.calib.body(freqText, nearHz, dev)   the calibrate/ppm request, or {err: "freq"}
 *   AB.calib.summary(answer)               the result line
 *
 * The shell (tabs, theme, Advanced, login, status pill) is the "app" store in app.js; the channel cards, the Channels tab
 * and the listening bar are in channels.js.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});

  /* ---------- calibration (pure helpers, tested in web_calib_test.go) ---------- */
  var NEAR_MAX_HZ = 50000; // calibrate/ppm accepts near_hz within 50 kHz of the known frequency
  var CAL_ERRORS = { not_running: "cal.err_not_running", not_tuned: "cal.err_not_tuned", busy: "cal.err_busy",
    no_carrier: "cal.err_no_carrier", timeout: "cal.err_timeout", ppm_unsupported: "cal.err_ppm_unsupported" };
  function calibBody(text, near, dev) {
    var p = AB.freq.parse(String(text || "").trim());
    if (p.err || !p.hz) return { err: "freq" };
    var b = { nominal_hz: p.hz };
    if (dev) b.device = dev;
    if (near && Math.abs(near - p.hz) <= NEAR_MAX_HZ) b.near_hz = Math.round(near);
    return b;
  }
  function fixed(v, dec) {
    var s = Number(v || 0).toFixed(dec);
    return AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",");
  }
  function calibSummary(r) {
    return AB.t("cal.result", { hz: (r.offset_hz > 0 ? "+" : "") + fixed(r.offset_hz, 0), err: (r.error_ppm > 0 ? "+" : "") + fixed(r.error_ppm, 2),
      ppm: r.ppm, before: r.ppm_before, snr: fixed(r.snr_db, 0) }) + (r.can_apply ? "" : " " + AB.t("cal.no_apply"));
  }
  AB.calib = { body: calibBody, summary: calibSummary };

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
    g.Alpine.data("abCalib", function () {
      return {
        on: false, dev: "", near: 0, freq: "", busy: false, res: null, applied: false, msg: "", err: "",
        open: function (det) {
          det = det || {};
          this.on = true; this.dev = det.dev || ""; this.near = det.hz || 0;
          if (det.nominal) this.freq = AB.freq.mhz(det.nominal, 3);
          this.res = null; this.applied = false; this.msg = ""; this.err = "";
        },
        close: function () { this.on = false; this.busy = false; },
        canApply: function () { return !!(this.res && this.res.can_apply && !this.applied); },
        measure: function () {
          var self = this, b = AB.calib.body(String(self.freq).replace(",", "."), self.near, self.dev);
          self.msg = ""; self.err = ""; self.res = null; self.applied = false;
          if (b.err) { self.err = AB.t("cal.err_freq"); return; }
          self.busy = true;
          AB.api.post("calibrate/ppm", b).then(function (r) {
            self.busy = false; self.res = r; self.dev = r.device;
            self.msg = AB.calib.summary(r);
          }, function (e) {
            self.busy = false;
            var k = CAL_ERRORS[(e && e.code) || ""];
            self.err = k ? AB.t(k) : AB.t("cal.err_other", { msg: (e && e.message) || "" });
          });
        },
        // apply writes the suggested correction into the dongle's configuration (drift tracking starts over from it)
        apply: function () {
          var self = this, r = self.res;
          if (!r) return;
          self.busy = true;
          AB.config.update(function (cfg) {
            var dev = (cfg.devices || []).filter(function (x) { return x.id === r.device; })[0];
            if (!dev) return false;
            dev.ppm = r.ppm;
          }).then(function () {
            self.busy = false; self.applied = true; self.msg = AB.t("cal.applied", { ppm: r.ppm, dev: r.device });
          }, function (e) {
            self.busy = false; self.err = AB.t("cal.err_other", { msg: AB.config.message(e) });
          });
        }
      };
    });
  });
})(window);

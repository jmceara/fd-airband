/* Airband UI: the first-use assistant: three steps, no technical word.
 *
 *   1. which dongles were found (and, when the units found are not in the configuration yet, one button to use them)
 *   2. where the antenna is (the position arrives with the nearby-airports suggestions, not available yet: the step says so)
 *   3. what to listen to: the button goes to the Channels tab (no channel yet) or to Listen
 *
 * It opens by itself, on the Listen tab, while no channel is configured and the assistant was not finished in this browser
 * (ab-wizard = "done"); "?wizard=1" opens it again. Adding the first channel closes it. While it is open the Listen tab
 * shows only the assistant (the design's screen).
 *
 *   AB.wizard.shouldOpen(channelCount, done, forced)   the rule above (tested in web_test.go)
 *   AB.wizard.summary(body)                            what step 1 says about GET devices
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;

  function shouldOpen(channels, done, forced) {
    if (forced) return true;
    return channels === 0 && !done;
  }

  // summary: usable = units that can be used here (configured or free), held = units another program holds, free = usable ones
  // that are not in the configuration yet (those the button claims).
  function summary(body) {
    var cfg = body.configured || [], det = body.detected || [], usable = [], held = [], free = [], dup = [];
    det.forEach(function (u) {
      var inCfg = cfg.some(function (c) { return AB.config.sameUnit(c, u); });
      if (!inCfg && (u.external || u.state === "busy")) held.push(u);
      else if (u.duplicate) dup.push(u); // same serial on 2+ dongles: never claimed by the button
      else { usable.push(u); if (!inCfg) free.push(u); }
    });
    // configured entries the manager does not list (remote receivers, IQ files) count as found
    var extra = cfg.filter(function (c) { return !det.some(function (u) { return AB.config.sameUnit(c, u); }); });
    return { usable: usable, held: held, free: free, dup: dup, count: usable.length + extra.length, extra: extra };
  }

  AB.wizard = { shouldOpen: shouldOpen, summary: summary };

  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abWizard", function () {
      return {
        open: false, sum: null, busy: false, err: "", checked: false, forced: false,
        init: function () {
          var self = this;
          self.forced = /(^|[?&])wizard=1(&|$)/.test(g.location.search);
          AB.channels.onChange(function () { self.eval(); });
          AB.app.onTab(function (name) { if (name === "listen") self.eval(); });
          self.eval();
        },
        eval: function () {
          if (!AB.channels.loaded()) return;
          var was = this.open;
          this.open = AB.wizard.shouldOpen(AB.channels.cards().length, AB.lsGet("ab-wizard") === "done", this.forced);
          this.$store.app.wizard = this.open;
          if (this.open && !was) this.load();
        },
        load: function () {
          var self = this;
          AB.api.get("devices").then(function (b) { self.sum = AB.wizard.summary(b); self.checked = true; }, function () { /* offline */ });
        },
        get names() { return this.sum ? this.sum.usable.map(function (u) { return u.name || u.tuner || u.id; }) : []; },
        get title() {
          void this.$store.app.i18n;
          if (!this.sum) return AB.t("wiz.looking");
          return AB.t(this.sum.count === 1 ? "wiz.found_one" : this.sum.count ? "wiz.found" : "wiz.found_none", { n: this.sum.count });
        },
        get text() {
          void this.$store.app.i18n;
          var s = this.sum;
          if (!s) return "";
          if (!s.count && !s.held.length) return AB.t("wiz.none_text");
          var t = s.usable.length ? AB.t(s.usable.length === 1 ? "wiz.ready_one" : "wiz.ready", { names: this.names.join(" · ") }) : "";
          if (s.held.length) t += (t ? " " : "") + AB.t(s.held.length === 1 ? "wiz.held_one" : "wiz.held", { n: s.held.length, owner: s.held[0].owner || AB.t("dev.other_program") });
          if (s.dup && s.dup.length) t += (t ? " " : "") + AB.t("wiz.dup", { n: s.dup.length, serial: s.dup[0].serial });
          return t;
        },
        get pill() { void this.$store.app.i18n; return this.sum && this.sum.count ? { cls: "ok", text: AB.t("wiz.drivers_ok") } : { cls: "warn", text: AB.t("wiz.no_dongle") }; },
        get canUse() { return !!(this.sum && this.sum.free.length); },
        get hasChannels() { return AB.channels.cards().length > 0; },
        // use puts the free units found in the configuration (bias-tee off, gain automatic)
        use: function () {
          var self = this, free = self.sum.free;
          self.busy = true; self.err = "";
          AB.config.update(function (cfg) {
            free.forEach(function (u) {
              if (!cfg.devices.some(function (x) { return AB.config.sameUnit(x, u); }))
                cfg.devices.push(AB.config.claimDevice(u, cfg.devices.map(function (x) { return x.id; })));
            });
          }).then(function () { self.busy = false; self.load(); }, function (e) {
            self.busy = false; self.err = AB.t("dev.err_save", { msg: AB.config.message(e) });
          });
        },
        rescan: function () {
          var self = this;
          AB.api.post("devices/rescan").then(null, function () { /* no manager */ }).then(function () { g.setTimeout(function () { self.load(); }, 1200); });
        },
        finish: function () {
          AB.lsSet("ab-wizard", "done");
          this.forced = false;
          AB.app.show(this.hasChannels ? "listen" : "channels");
          this.eval();
        }
      };
    });
  });
})(window);

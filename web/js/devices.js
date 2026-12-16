/* Airband UI: the Devices tab: one card per dongle or remote receiver, plus the units found but not in use.
 *
 * Data is GET devices (configured entries, the engine's counters with the driver's Capabilities, and what the device manager
 * detected, who holds it), GET plan (scan windows and cycle) and GET config (the scan timing). The first two are polled every
 * 3 s while the tab is shown (they are served from memory); GET config is read on entry and after every save. A change is
 * written as soon as the field loses focus (the design has no Save button) with AB.config.update: read the document, change
 * the one device, write it back. The poll never touches a field the operator is editing: it refreshes the live part
 * of a card (state, counters, capabilities) and only re-reads the form when the configuration changed behind the page's back and
 * nothing in that card is unsaved.
 *
 * The antenna feed ("Power the antenna (bias-tee)") follows the driver's Capabilities (AB.devices.biasView):
 *   - hidden when the driver cannot switch it (BiasTee false), e.g. a remote rtl_tcp receiver, or when the device is not open
 *     and its capabilities are therefore unknown;
 *   - on and disabled, with a warning, when the dongle forces it on (BiasTeeLocked: the RTL-SDR Blog EEPROM setting);
 *   - otherwise a switch, off by default; when it is on, the note says whether the dongle confirmed it by reading the state back
 *     (BiasTeeReader: Airspy, SoapySDR) or cannot be asked (librtlsdr).
 *
 *   AB.devices.biasView(caps, cfgDevice)   {shown, checked, disabled, note, cls}
 *   AB.devices.build(body, plan, cfg)      the card models
 *   AB.devices.formOf(cfgDevice, caps) / applyForm(cfg, card)   form state <-> configuration
 *
 * Two automatic features have their switch in Advanced mode, both on unless switched off (only "off" is written):
 *   - "Smart gain" (smart_gain): with Gain on Automatic, the receiver steps an 8-bit dongle's gain table itself (down while
 *     the converter clips, up while the noise sits under the converter's own noise). Shown for RTL-SDR and rtl_tcp.
 *   - "Follow frequency drift" (ppm_tracking): the correction follows the slow drift measured on the strong carriers.
 *     Shown when the driver takes a correction.
 * "Calibrate on a known carrier" opens the calibration bar under the spectrum (ui.js, abCalib) for this dongle.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var POLL_MS = 3000;
  var REMOTE = { rtltcp: 1, spyserver: 1, soapy: 1, sdrpp: 1 };
  var SMART_GAIN = { rtlsdr: 1, rtltcp: 1 }; // 8-bit receivers with a gain table
  var DEFAULT_RATES = [2048000, 2400000, 1024000];
  var RECOMMENDED = 2048000;
  var BIAS_NOTE = { locked: "dev.bias_locked", confirmed: "dev.bias_confirmed", mismatch: "dev.bias_mismatch", unconfirmed: "dev.bias_unconfirmed", unverified: "dev.bias_unverified" };

  var SCOPE_KEY = "ab.devices.scope";
  function scopeGet() {
    try { return g.localStorage.getItem(SCOPE_KEY) === "present" ? "present" : "all"; } catch (e) { return "all"; }
  }

  // rfText: the RF-health line of a dongle (its noise floor, and the rise while the alarm is on).
  function rfText(rf) {
    var floor = Math.round(rf.floor_db);
    return rf.alarm ? AB.t("dev.rf_alarm", { floor: floor, db: Math.round(rf.rise_db) }) : AB.t("dev.rf_ok", { floor: floor });
  }

  function num(v, dec) {
    var s = (Math.round(v * Math.pow(10, dec)) / Math.pow(10, dec)).toFixed(dec);
    return AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",");
  }
  function mhz(hz, dec) { return num(hz / 1e6, dec); }
  // short: 49.6 -> "49,6", 0 -> "0" (no needless decimal)
  function short(v) {
    var s = String(Math.round(v * 10) / 10);
    return AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",");
  }
  // rateLabel: 2048000 -> "2,048 MS/s", 2400000 -> "2,4 MS/s"
  function rateLabel(r) {
    var s = String(r / 1e6);
    return (AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",")) + " MS/s";
  }

  /* ---------- the antenna feed ---------- */
  // biasView says how the "Power the antenna" switch is shown. caps is the device's DeviceCaps from GET devices (null = not open);
  // cfg is the configured device. note is "" or locked | confirmed | mismatch | unconfirmed | unverified; cls is the note's style.
  function biasView(caps, cfg) {
    var v = { shown: false, checked: false, disabled: false, note: "", cls: "" };
    if (!caps) return v;
    if (caps.bias_tee_locked) { v.shown = true; v.checked = true; v.disabled = true; v.note = "locked"; v.cls = "wrn"; return v; }
    if (!caps.bias_tee) return v;
    v.shown = true;
    v.checked = !!(cfg && cfg.bias_tee);
    var on = caps.bias_tee_on;
    if (caps.bias_tee_read) {
      if (on === true || on === false) {
        if (on === v.checked) { if (v.checked) { v.note = "confirmed"; v.cls = "ok"; } }
        else { v.note = "mismatch"; v.cls = "wrn"; }
      } else if (v.checked) { v.note = "unconfirmed"; v.cls = "wrn"; }
    } else if (v.checked) { v.note = "unverified"; v.cls = ""; }
    return v;
  }

  /* ---------- form <-> configuration ---------- */
  function ratesOf(caps) {
    var l = caps && caps.sample_rates && caps.sample_rates.length > 1 ? caps.sample_rates : DEFAULT_RATES;
    return l.slice().sort(function (a, b) { return a - b; });
  }
  // formOf: the card's editable fields from the configured device.
  function formOf(cfg) {
    var manual = cfg.gain && cfg.gain !== "auto" && isFinite(Number(cfg.gain));
    return { gain: manual ? "manual" : "auto", gainDb: manual ? String(cfg.gain) : "", ppm: cfg.ppm || 0, rate: String(cfg.sample_rate || 0),
      bias: !!cfg.bias_tee, iq: cfg.iq_correction !== false, smart: cfg.smart_gain !== false, track: cfg.ppm_tracking !== false };
  }
  // applyForm writes the card's fields into the configuration (the device and, for a scanning dongle, the shared scan timing).
  function applyForm(cfg, card) {
    var dev = (cfg.devices || []).filter(function (x) { return x.id === card.id; })[0];
    if (!dev) return false;
    var f = card.f;
    dev.gain = f.gain === "manual" && f.gainDb !== "" && isFinite(Number(f.gainDb)) ? String(Number(f.gainDb)) : "auto";
    dev.ppm = Math.round(Number(f.ppm) || 0);
    dev.sample_rate = Number(f.rate) || 0;
    if (!card.bias.disabled) dev.bias_tee = !!f.bias;
    // "Correct IQ": absent = on, so only "off" is written; Airspy corrects in its driver and never carries the key
    if (dev.driver !== "airspy" && f.iq === false) dev.iq_correction = false;
    else delete dev.iq_correction;
    // "Smart gain" and "Follow frequency drift": absent = on, so only "off" is written
    if (f.smart === false && SMART_GAIN[dev.driver]) dev.smart_gain = false;
    else delete dev.smart_gain;
    if (f.track === false && dev.driver !== "iqfile") dev.ppm_tracking = false;
    else delete dev.ppm_tracking;
    if (card.isScan) {
      if (f.dwell !== "" && isFinite(Number(f.dwell))) cfg.scan.dwell_ms = Math.round(Number(f.dwell));
      if (f.hold !== "" && isFinite(Number(f.hold))) cfg.scan.max_hold_s = Math.round(Number(f.hold));
    }
    return true;
  }

  // setEnabled flips one configured device; false = nothing to write.
  function setEnabled(cfg, id, on) {
    var dev = (cfg.devices || []).filter(function (x) { return x.id === id; })[0];
    if (!dev || (dev.enabled !== false) === !!on) return false;
    dev.enabled = !!on;
    return true;
  }

  /* ---------- card models ---------- */
  function stateLine(m, dc, absent) {
    if (absent) return { cls: "bad", text: AB.t("dev.st_absent") };
    if (dc && dc.enabled === false) return { cls: "", text: AB.t("dev.st_off") };
    var st = m && m.state;
    if (st === "running") {
      // a remote receiver whose network does not carry its stream (blocks lost on the way, less than 90 % arriving)
      if (m.link && m.link.slow) return { cls: "warn", text: AB.t("dev.st_slow") };
      if (m.mode === "scan") return { cls: "warn", text: AB.t("dev.st_scan") };
      return { cls: "ok", text: AB.t("dev.st_live") };
    }
    if (st === "failed") return { cls: "bad", text: AB.t("dev.st_failed") };
    if (st === "absent") return { cls: "bad", text: AB.t("dev.st_absent") };
    if (st === "ended") return { cls: "", text: AB.t("dev.st_ended") };
    return { cls: "", text: AB.t("dev.st_wait") };
  }

  function planWindows(plan, id) {
    var out = { centres: [], cycle: 0 };
    if (!plan || !plan.devices) return out;
    plan.devices.forEach(function (dp) {
      if (dp.device !== id || dp.mode !== "scan") return;
      out.cycle = dp.cycle_ms || 0;
      (dp.windows || []).forEach(function (w) {
        var win = plan.windows && plan.windows[w];
        if (win) out.centres.push((win.lo_hz + win.hi_hz) / 2);
      });
      out.centres.sort(function (a, b) { return a - b; }); // lowest frequency first, whatever the scan order
    });
    return out;
  }

  // build joins the three polled documents into the cards: the configured devices first (in configuration order), then the
  // units the manager found that are not in the configuration (free ones can be claimed, held ones say who holds them).
  // scope "present" hides the configured local dongles that are not plugged in now (the saved settings stay in the file).
  function build(body, plan, cfg, scope) {
    var cards = [], n = 0, seen = {};
    var metrics = {};
    (body.metrics || []).forEach(function (m) { metrics[m.id] = m; });
    (body.configured || []).forEach(function (dc) {
      var det = (body.detected || []).filter(function (x) { return AB.config.sameUnit(dc, x); })[0];
      if (det) seen[det.key] = true;
      var remote = !!REMOTE[dc.driver], file = dc.driver === "iqfile";
      // absent: a local dongle in the configuration that the device manager no longer sees (remote receivers and files cannot be told)
      var absent = !!body.managed && !remote && !file && !det;
      if (absent && scope === "present") return;
      var m = metrics[dc.id], caps = (m && m.caps) || null, st = stateLine(m, dc, absent);
      var title;
      if (remote) title = AB.t("dev.title_remote", { name: dc.id });
      else if (file) title = AB.t("dev.title_file", { name: String(dc.url || dc.id).split(/[\\/]/).pop() });
      else title = AB.t("dev.title", { n: ++n, name: (det && (det.name || det.tuner)) || dc.id });
      var kv = [];
      if (remote) kv.push({ k: AB.t("dev.kv_addr"), v: maskUrl(dc.url), mono: true });
      else if (dc.serial || (det && det.serial)) kv.push({ k: AB.t("dev.kv_serial"), v: dc.serial || det.serial, mono: true });
      var isScan = !!(m && m.mode === "scan" && m.state === "running");
      if (m && m.state === "running" && !isScan && m.centre_hz) kv.push({ k: AB.t("dev.kv_centre"), v: mhz(m.centre_hz, 3) + " MHz", mono: true });
      if (isScan) {
        var pw = planWindows(plan, dc.id);
        if (pw.centres.length) kv.push({ k: AB.t("dev.kv_windows"), v: pw.centres.map(function (c) { return mhz(c, 2); }).join(" · ") + " MHz", mono: true });
        if (pw.cycle) kv.push({ k: AB.t("dev.kv_cycle"), v: num(pw.cycle / 1000, 1) + " s", mono: true });
      }
      if (m) kv.push({ k: AB.t("dev.kv_lost"), v: String((m.dropped || 0) + (m.gaps || 0)), mono: true });
      if (caps && caps.remote && caps.max_span_hz) kv.push({ k: AB.t("dev.kv_span"), v: spanText(caps.max_span_hz), mono: true });
      if (m && m.link && m.link.ready) kv.push({ k: AB.t("dev.kv_link"), v: AB.t("dev.link_val", { got: num(m.link.got_mbps, 1), need: num(m.link.need_mbps, 1) }), mono: true });
      if (m && m.iq) kv.push({ k: AB.t("dev.kv_dc"), v: num(m.iq.dc_dbfs, 0) + " dBFS", mono: true });
      if (m && m.gain && m.gain.mode === "smart") kv.push({ k: AB.t("dev.kv_gain_now"), v: AB.t("dev.gain_now", { db: short(m.gain.db), n: m.gain.steps || 0 }), mono: true });
      if (m && m.ppm && (m.ppm.offset || m.ppm.observations)) {
        kv.push({ k: AB.t("dev.kv_ppm_now"), v: AB.t("dev.ppm_now", { ppm: m.ppm.applied, drift: num(m.ppm.measured_ppm || 0, 2) }), mono: true });
      }
      if (m && m.rf && m.rf.ready) kv.push({ k: AB.t("dev.kv_rf"), v: rfText(m.rf), mono: true });
      if (m && m.err && dc.enabled !== false) kv.push({ k: AB.t("dev.kv_error"), v: m.err, mono: false });
      var gains = caps && caps.gains_db && caps.gains_db.length ? caps.gains_db : null;
      cards.push({
        key: "c-" + dc.id, kind: "cfg", id: dc.id, absent: absent, on: dc.enabled !== false, title: title, pillCls: st.cls, pillText: st.text, kv: kv, remote: remote, file: file,
        isScan: isScan, caps: caps, bias: biasView(caps, dc), iqShown: dc.driver !== "airspy", canGain: !file, canPPM: !file && (!caps || caps.ppm !== false),
        smartShown: !!SMART_GAIN[dc.driver], trackShown: !file && (!caps || caps.ppm !== false), running: !!(m && m.state === "running"),
        rates: ratesOf(caps).map(function (r) { return { v: String(r), t: rateLabel(r) + (r === RECOMMENDED ? " " + AB.t("dev.recommended") : "") }; }),
        gainHint: gains ? AB.t("dev.gain_hint", { lo: short(gains[0]), hi: short(gains[gains.length - 1]), n: gains.length }) : "",
        sig: JSON.stringify([dc, isScan ? [cfg.scan.dwell_ms, cfg.scan.max_hold_s] : 0])
      });
    });
    (body.detected || []).forEach(function (det) {
      if (seen[det.key]) return;
      var held = det.external || (det.owner && det.state === "busy") || det.state === "busy";
      var c = { key: "d-" + det.key, kind: held ? "held" : "free", id: det.id, det: det, remote: false, kv: [], bias: { shown: false } };
      c.title = AB.t("dev.title", { n: ++n, name: det.name || det.tuner || det.id });
      if (held) {
        c.pillCls = ""; c.pillText = AB.t("dev.held_by", { owner: det.owner || AB.t("dev.other_program") });
        c.text = AB.t("dev.held_text", { owner: det.owner || AB.t("dev.other_program") });
      } else if (det.duplicate) {
        // two or more dongles report this serial: which one is which cannot be known, so it is not offered
        c.kind = "dup"; c.pillCls = "warn"; c.pillText = AB.t("dev.st_ambiguous");
        c.text = AB.t("dev.dup_text", { serial: det.serial });
        c.kv.push({ k: AB.t("dev.kv_serial"), v: det.serial, mono: true });
      } else {
        c.pillCls = det.err ? "bad" : ""; c.pillText = det.err ? AB.t("dev.st_failed") : AB.t("dev.available");
        c.text = AB.t("dev.free_text");
        if (det.serial) c.kv.push({ k: AB.t("dev.kv_serial"), v: det.serial, mono: true });
        if (det.err) c.kv.push({ k: AB.t("dev.kv_error"), v: det.err, mono: false });
      }
      c.canSerial = det.driver === "rtlsdr" && (c.kind === "free" || c.kind === "dup");
      c.sig = JSON.stringify(det);
      cards.push(c);
    });
    return cards;
  }

  // nextSerial suggests an 8-digit serial no listed RTL-SDR has (identical dongles all ship with 00000001).
  function nextSerial(detected) {
    var used = {};
    (detected || []).forEach(function (u) { if (u.serial) used[u.serial] = true; });
    for (var n = 2; n < 100000000; n++) {
      var s = String(n); s = "00000000".slice(s.length) + s;
      if (!used[s]) return s;
    }
    return "";
  }

  // recommend: the free dongle to offer instead of one that is held (a VHF/UHF one first: an HF-only receiver comes last).
  // Free = found, not held by anyone, not an ambiguous serial, not failing, and not in the configuration. null: none.
  function recommend(body) {
    var cfg = body.configured || [];
    var f = (body.detected || []).filter(function (u) {
      return !u.external && u.state !== "busy" && u.state !== "lost" && !u.duplicate && !u.err &&
        !cfg.some(function (x) { return AB.config.sameUnit(x, u); });
    });
    return f.filter(function (u) { return u.driver !== "airspyhf"; })[0] || f[0] || null;
  }

  // REMOTE_TYPES: the receivers reached by an address. The type is chosen first; only then is the address asked for,
  // and the scheme is written by the page (the operator never types "rtl_tcp://").
  var REMOTE_TYPES = [
    { k: "rtltcp", scheme: "rtl_tcp://", ph: "192.0.2.20:1234", name: "rtl_tcp", hint: "dev.rt_rtltcp" },
    { k: "spyserver", scheme: "spyserver://", ph: "spy.example:5555", name: "SpyServer", hint: "dev.rt_spyserver" },
    { k: "soapy", scheme: "soapy://remote=", ph: "192.0.2.30", name: "SoapyRemote", hint: "dev.rt_soapy" },
    { k: "sdrpp", scheme: "sdrpp://", ph: "192.0.2.40:5259", name: "SDR++ server", hint: "dev.rt_sdrpp" }
  ];
  function remoteType(k) { return REMOTE_TYPES.filter(function (t) { return t.k === k; })[0] || null; }
  // remoteUrl: the address the configuration takes for a type and what was typed (a pasted scheme is dropped). "" = none.
  function remoteUrl(k, addr) {
    var t = remoteType(k), a = String(addr || "").trim().replace(/^[a-z_+]+:\/\//i, "").replace(/^remote=/i, "");
    return t && a ? t.scheme + a : "";
  }

  // maskUrl hides the credentials an address may carry ("user:password@", password=… arguments) before it is shown
  function maskUrl(u) {
    return String(u || "").replace(/(:\/\/(?:remote=)?(?:tcp:\/\/)?[^:@\/\s,]*):[^@\/\s,]*@/g, "$1:***@")
      .replace(/\b((?:[a-z0-9_]+:)?[a-z0-9_]*(?:pass|key|token|secret|auth)[a-z0-9_]*)=[^,\s]*/gi, "$1=***");
  }
  // spanText: 750000 -> "750 kHz", 2400000 -> "2,4 MHz"
  function spanText(hz) { return hz >= 1e6 ? short(hz / 1e6) + " MHz" : Math.round(hz / 1000) + " kHz"; }

  // testView turns the answer of POST devices/remote/test into the rows and the verdict the add card shows.
  function testView(a) {
    var rows = [], v = { rows: rows, cls: "", text: "" };
    rows.push({ k: AB.t("dev.kv_model"), v: a.tuner ? a.name + " · " + a.tuner : a.name });
    if (a.read_only) rows.push({ k: AB.t("dev.kv_control"), v: AB.t("dev.read_only") });
    if (a.freq_max_hz) rows.push({ k: AB.t("dev.kv_range"), v: mhz(a.freq_min_hz, 0) + "–" + mhz(a.freq_max_hz, 0) + " MHz", mono: true });
    rows.push({ k: AB.t("dev.kv_stream"), v: rateLabel(a.rate) + " · " + a.format, mono: true });
    if (a.span_hz) rows.push({ k: AB.t("dev.kv_span"), v: spanText(a.span_hz), mono: true });
    if (a.measured) {
      rows.push({ k: AB.t("dev.kv_link"), v: AB.t("dev.link_val", { got: num(a.measured_mbps, 1), need: num(a.need_mbps, 1) }), mono: true });
      v.cls = a.sustains ? "ok" : "warn";
      v.text = AB.t(a.sustains ? "dev.test_ok" : "dev.test_slow");
    } else {
      rows.push({ k: AB.t("dev.kv_link"), v: AB.t("dev.link_need", { need: num(a.need_mbps, 1) }), mono: true });
      v.text = AB.t("dev.test_connected");
    }
    return v;
  }

  AB.devices = { setEnabled: setEnabled, maskUrl: maskUrl, spanText: spanText, testView: testView, nextSerial: nextSerial, biasView: biasView, build: build, formOf: formOf, applyForm: applyForm, rateLabel: rateLabel, ratesOf: ratesOf,
    recommend: recommend, REMOTE_TYPES: REMOTE_TYPES, remoteType: remoteType, remoteUrl: remoteUrl };

  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]; });
  }

  /* ---------- Alpine component ---------- */
  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abDevices", function () {
      return {
        scope: scopeGet(),
        cards: [], cfg: null, loaded: false, timer: 0, rescanning: false, lastScan: "", rtype: "", url: "", urlMsg: "", urlErr: "", adding: false,
        testing: false, tres: null,
        init: function () {
          var self = this;
          AB.app.onTab(function (name) {
            if (name === "devices") { self.load(true); } else self.stop();
          });
        },
        stop: function () { if (this.timer) g.clearTimeout(this.timer); this.timer = 0; },
        schedule: function () {
          var self = this;
          if (self.timer || AB.app.tab() !== "devices") return;
          self.timer = g.setTimeout(function () { self.timer = 0; if (!d.hidden) self.load(false); else self.schedule(); }, POLL_MS);
        },
        // load reads the documents; withConfig also re-reads the configuration (entry and after a save)
        load: function (withConfig) {
          var self = this;
          Promise.all([AB.api.get("devices"), AB.api.get("plan").then(null, function () { return null; }),
            withConfig || !self.cfg ? AB.config.get() : Promise.resolve(self.cfg)]).then(function (r) {
            self.cfg = r[2];
            self.body = r[0];
            self.plan = r[1];
            self.refresh();
            self.loaded = true;
          }, function () { /* the status pill already says the receiver cannot be reached */ }).then(function () { self.schedule(); });
        },
        refresh: function () {
          if (!this.body || !this.cfg) return;
          var next = AB.devices.build(this.body, this.plan, this.cfg, this.scope), old = {}, i, k;
          this.cards.forEach(function (c) { old[c.key] = c; });
          var list = next.map(function (c) {
            var o = old[c.key];
            if (!o) { c.f = c.kind === "cfg" ? this.formFor(c) : (c.canSerial ? { open: false, sn: nextSerial(this.body.detected) } : null); c.dirty = false; c.msg = ""; c.err = ""; c.busy = false; c.confirm = false; c.settleUntil = 0; return c; }
            var f = o.f, dirty = o.dirty, msg = o.msg, err = o.err, busy = o.busy, confirm = o.confirm, settle = o.settleUntil;
            if (c.kind === "cfg" && !dirty && o.sig !== c.sig) f = this.formFor(c);
            if (c.kind !== "cfg" && c.canSerial && (!f || f.sn === undefined)) f = { open: false, sn: nextSerial(this.body.detected) };
            for (k in c) if (k !== "f") o[k] = c[k];
            o.f = f; o.dirty = dirty; o.msg = msg; o.err = err; o.busy = busy; o.confirm = confirm; o.settleUntil = settle;
            return o;
          }, this);
          var same = list.length === this.cards.length;
          for (i = 0; same && i < list.length; i++) if (list[i] !== this.cards[i]) same = false;
          if (!same) this.cards = list;
        },
        formFor: function (c) {
          var dc = (this.cfg.devices || []).filter(function (x) { return x.id === c.id; })[0] || {};
          var f = AB.devices.formOf(dc);
          f.dwell = String(this.cfg.scan.dwell_ms);
          f.hold = String(this.cfg.scan.max_hold_s);
          return f;
        },
        // setScope chooses what the tab lists: every configured dongle ("all") or only the ones plugged in now ("present")
        setScope: function (v) {
          this.scope = v === "present" ? "present" : "all";
          try { g.localStorage.setItem(SCOPE_KEY, this.scope); } catch (e) { /* private mode: the choice lasts until reload */ }
          this.refresh();
        },
        // the bias switch shows what is configured; the note under it what the dongle confirmed
        biasNote: function (c) {
          void this.$store.app.i18n;
          if (!c.bias || !c.bias.note) return "";
          // right after a write the read-back may still show the old state: do not warn about a mismatch for a moment
          if (c.bias.note === "mismatch" && c.settleUntil > Date.now()) return "";
          return AB.t(BIAS_NOTE[c.bias.note]);
        },
        // save writes the card's fields (the design has no Save button: a field is saved when it loses focus)
        save: function (c) {
          var self = this;
          if (c.busy) { c.again = true; return; }
          c.busy = true; c.err = ""; c.msg = "";
          var f = JSON.parse(JSON.stringify(c.f)); // what the operator had when the field lost focus
          AB.config.update(function (cfg) { return AB.devices.applyForm(cfg, { id: c.id, f: f, isScan: c.isScan, bias: c.bias }); }).then(function (cfg) {
            c.busy = false; c.dirty = false; c.msg = AB.t("dev.saved");
            c.settleUntil = Date.now() + 2500;
            g.setTimeout(function () { self.load(false); }, 1500);
            self.cfg = cfg;
            return AB.api.get("devices").then(function (b) { self.body = b; }, function () { /* next poll */ });
          }).then(function () {
            self.refresh();
            if (c.again) { c.again = false; self.save(c); }
          }, function (e) {
            c.busy = false; c.again = false; c.err = AB.t("dev.err_save", { msg: AB.config.message(e) });
          });
        },
        touch: function (c) { c.dirty = true; c.msg = ""; },
        // setEnabled switches one dongle on or off: the receiver opens or releases only that one, the others keep playing
        setEnabled: function (c, on) {
          var self = this;
          c.busy = true; c.err = ""; c.msg = ""; c.on = on;
          AB.config.update(function (cfg) { return AB.devices.setEnabled(cfg, c.id, on); }).then(function (cfg) {
            self.cfg = cfg; c.busy = false;
            self.load(false);
            g.setTimeout(function () { self.load(false); }, 1500);
          }, function (e) {
            c.busy = false; c.on = !on; c.err = AB.t("dev.err_save", { msg: AB.config.message(e) });
          });
        },
        // calibrate opens the calibration bar under the spectrum for this dongle (the operator then right-clicks a carrier or types it)
        calibrate: function (c) {
          AB.app.show("listen");
          d.dispatchEvent(new g.CustomEvent("ab:calibrate", { detail: { dev: c.id } }));
        },
        setGainDb: function (c) { c.dirty = true; if (c.f.gainDb !== "") c.f.gain = "manual"; },
        claim: function (c) {
          var self = this;
          c.busy = true; c.err = "";
          AB.config.update(function (cfg) {
            if (cfg.devices.some(function (x) { return AB.config.sameUnit(x, c.det); })) return false;
            cfg.devices.push(AB.config.claimDevice(c.det, cfg.devices.map(function (x) { return x.id; })));
          }).then(function (cfg) { self.cfg = cfg; c.busy = false; return AB.channels.reload(); }).then(function () { self.load(true); },
            function (e) { c.busy = false; c.err = AB.t("dev.err_save", { msg: AB.config.message(e) }); });
        },
        // remove drops a remote receiver (two steps: the first click asks)
        remove: function (c) {
          var self = this;
          if (!c.confirm) { c.confirm = true; return; }
          c.busy = true; c.err = "";
          AB.config.update(function (cfg) {
            cfg.devices = cfg.devices.filter(function (x) { return x.id !== c.id; });
          }).then(function (cfg) { self.cfg = cfg; c.busy = false; self.load(true); }, function (e) {
            c.busy = false; c.confirm = false; c.err = AB.t("dev.err_save", { msg: AB.config.message(e) });
          });
        },
        // writeSerial gives a free RTL-SDR its own serial in the EEPROM (two clicks; the server keeps a copy of the EEPROM first)
        writeSerial: function (c) {
          var self = this, sn = String(c.f.sn || "").trim();
          c.err = ""; c.msg = "";
          if (!/^[A-Za-z0-9]{1,8}$/.test(sn)) { c.err = AB.t("dev.sn_bad"); c.confirm = false; return; }
          if (!c.confirm) { c.confirm = true; return; }
          c.busy = true;
          AB.api.post("devices/serial", { key: c.det.key, serial: sn }).then(function (r) {
            c.busy = false; c.confirm = false; c.f.open = false;
            c.msg = AB.t("dev.sn_done", { old: r.old, serial: r.serial, backup: r.backup });
            g.setTimeout(function () { self.load(false); }, 1200);
          }, function (e) {
            c.busy = false; c.confirm = false;
            c.err = AB.t("dev.sn_failed", { msg: (e && e.message) || "" });
          });
        },
        // rescan asks the device manager to list again; the button says so until the next read shows the result
        rescan: function () {
          var self = this;
          self.rescanning = true;
          AB.api.post("devices/rescan").then(null, function () { /* no device manager: the list stays */ }).then(function () {
            g.setTimeout(function () { self.rescanning = false; self.lastScan = new Date().toLocaleTimeString(); self.load(false); }, 1200);
          });
        },
        get empty() { return this.loaded && !this.cards.length; },
        get foundCount() { return this.cards.filter(function (c) { return c.kind !== "cfg" || !c.remote; }).length; },
        get rt() { return AB.devices.remoteType(this.rtype); },
        pickType: function (k) { this.rtype = this.rtype === k ? "" : k; this.url = ""; this.urlMsg = ""; this.urlErr = ""; this.tres = null; },
        // testRemote connects to the address typed, shows the model, the ranges and whether the network carries the stream
        testRemote: function () {
          var self = this, u = AB.devices.remoteUrl(self.rtype, self.url);
          self.urlMsg = ""; self.urlErr = ""; self.tres = null;
          if (!u) { self.urlErr = AB.t("dev.remote_bad"); return; }
          self.testing = true;
          AB.api.post("devices/remote/test", { url: u }).then(function (a) {
            self.testing = false; self.tres = AB.devices.testView(a);
          }, function (e) {
            self.testing = false; self.urlErr = AB.t("dev.test_failed", { msg: (e && e.message) || "" });
          });
        },
        // askHeld: a dongle another program holds is never taken; the dialog names a free one to use instead
        askHeld: function (c) {
          var self = this, rec = AB.devices.recommend(self.body || {}), owner = c.det.owner || AB.t("dev.other_program");
          var name = rec ? rec.name || rec.tuner || rec.id : "";
          var html = "<p>" + esc(AB.t("dev.held_ask", { owner: owner })) + "</p>" + (rec ?
            '<div class="rec-box"><b>' + esc(AB.t("dev.rec_title", { name: name, serial: rec.serial || "—" })) + '</b><br><span class="small muted">' + esc(AB.t("dev.rec_text")) + "</span></div>" :
            '<p class="small muted">' + esc(AB.t("dev.rec_none")) + "</p>");
          AB.ask({ title: AB.t("dev.held_title", { name: c.title }), body: { html: html }, yes: rec ? AB.t("dev.rec_use", { name: name }) : "" }).then(function (a) {
            if (a !== "yes" || !rec) return;
            var card = self.cards.filter(function (x) { return x.det && x.det.key === rec.key; })[0];
            if (card) self.claim(card);
          });
        },
        // add a remote receiver: the type first, then its address (the scheme is written here)
        addRemote: function () {
          var self = this;
          self.urlMsg = ""; self.urlErr = "";
          var dev = AB.config.remoteDevice(AB.devices.remoteUrl(self.rtype, self.url), self.cfg ? self.cfg.devices.map(function (x) { return x.id; }) : []);
          if (!dev) { self.urlErr = AB.t("dev.remote_bad"); return; }
          self.adding = true;
          AB.config.update(function (cfg) { cfg.devices.push(dev); }).then(function (cfg) {
            self.cfg = cfg; self.adding = false; self.url = ""; self.rtype = ""; self.tres = null; self.urlMsg = AB.t("dev.remote_added", { name: dev.id });
            self.load(true);
          }, function (e) { self.adding = false; self.urlErr = AB.t("dev.err_save", { msg: AB.config.message(e) }); });
        }
      };
    });
  });
})(window);

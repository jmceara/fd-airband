/* Airband UI: the Activity tab: the paginated transmission log with a player, and the busy-hours map.
 *
 * The list is paged by the server (GET activity?channel&from&limit&offset, newest first): one page is held, "Previous" and
 * "Next" ask for the next one. The counters and the busy-hours map come from GET activity/summary (totals and, per channel,
 * 24 hourly counts in the viewer's time zone). Nothing here is polled: the tab loads on entry and on an operator action.
 * A recording is played with an audio element on GET recordings/{id}; one plays at a time.
 *
 *   AB.activity.range(period, now)   {from, to} in Unix ms for "hour" | "today" | "week"
 *   AB.activity.rows(items, ...)     the table rows (time, channel, duration, level, SNR, recording)
 *   AB.activity.heat(summary, chs)   the cells of the busy-hours map
 *   AB.activity.aircraft(list)       the "aircraft nearby" text of a row (ADS-B from the host: an indication, never a claim)
 *   AB.activity.alertOf(frame)       the banner line of a keyword frame (ws/events {t:"kw"}: a transcript with an alert word)
 *   AB.activity.alerts()             the alerts of this session still on show (newest first, at most 20)
 *
 * The aircraft column and filter appear only when the host supplies aircraft positions (GET status watch.aircraft_source).
 * The text search (q) and the "with text" filter go to the server (GET activity?q=&has_text=1); a row whose transcript raised
 * an alert in this session is marked.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var PAGE = 20;
  var PERIODS = ["hour", "today", "week"];

  function pad(n) { return n < 10 ? "0" + n : String(n); }
  function num1(v) {
    var s = (Math.round(v * 10) / 10).toFixed(1);
    return AB.i18n && AB.i18n.lang && AB.i18n.lang() === "en" ? s : s.replace(".", ",");
  }

  // range gives the period's start (and no end) in Unix ms; "today" starts at the viewer's midnight.
  function range(period, now) {
    var t = new Date(now);
    if (period === "hour") return { from: now - 3600000, to: 0 };
    if (period === "week") return { from: now - 7 * 86400000, to: 0 };
    return { from: new Date(t.getFullYear(), t.getMonth(), t.getDate()).getTime(), to: 0 };
  }

  // clock: "14:32:07" (with the day, "29/11 14:32", when the period is longer than today)
  function clock(ms, withDay) {
    var t = new Date(ms), s = pad(t.getHours()) + ":" + pad(t.getMinutes()) + ":" + pad(t.getSeconds());
    return withDay ? pad(t.getDate()) + "/" + pad(t.getMonth() + 1) + " " + s : s;
  }

  // dur: "1 h 47 min", "12 min", "4,1 s" for a total of milliseconds
  function dur(ms) {
    var s = Math.round(ms / 1000);
    if (s < 60) return num1(ms / 1000) + " s";
    var m = Math.round(s / 60);
    if (m < 60) return m + " min";
    var h = Math.floor(m / 60);
    return h + " h " + (m % 60) + " min";
  }

  // waveform: the decorative bars of the design, from the row id (not the audio: it only says "there is a recording")
  function waveform(id) {
    var out = [];
    for (var i = 0; i < 18; i++) out.push(3 + Math.round(Math.abs(Math.sin(i * 1.7 + id)) * 12));
    return out;
  }

  function nameOf(id) {
    var c = AB.channels && AB.channels.get(id);
    return (c && c.label) || id;
  }

  // aircraft: "PTABC 800 ft 3 km · GLO1234 3000 ft 9,5 km" (callsign or address; the altitude when known), at most 3 shown
  function aircraft(list) {
    return (list || []).slice(0, 3).map(function (a) {
      var s = a.callsign || a.hex;
      if (a.alt_ft != null) s += " " + a.alt_ft + " ft";
      return s + " " + num1(a.dist_km) + " km";
    }).join(" · ") + ((list || []).length > 3 ? " · +" + (list.length - 3) : "");
  }

  // rows turns one page of GET activity into table rows.
  function rows(items, withDay, playing) {
    return (items || []).map(function (e) {
      var at = Date.parse(e.start);
      return {
        id: e.id, key: e.id, time: clock(at, withDay), name: nameOf(e.channel), dur: num1((e.duration_ms || 0) / 1000) + " s",
        level: Math.round(e.level_db) + " dBFS", snr: num1(e.snr_db) + " dB", file: !!e.file, playing: playing === e.id,
        bars: e.file ? waveform(e.id) : [], cut: !!e.cut, ac: aircraft(e.aircraft), acTitle: (e.aircraft || []).map(function (a) {
          return (a.callsign ? a.callsign + " " : "") + a.hex; }).join(", "),
        hit: alerted(e.id), side: e.side || "", rep: e.repeat_of || 0,
        text: e.transcript && e.transcript.text ? e.transcript.text : "",
        textTitle: e.transcript ? AB.t("act.text_title", { conf: Math.round((e.transcript.confidence || 0) * 100), engine: e.transcript.engine || "" }) : ""
      };
    });
  }

  /* ---------- keyword alerts (from ws/events while it is open) ---------- */
  var ALERTS = [], MAXALERTS = 20, alertHooks = [], HITS = [];
  // alerted: the row raised an alert in this session (the mark stays after the banner line is dismissed)
  function alerted(id) { return HITS.indexOf(id) >= 0; }
  // alertOf: the banner line of a keyword frame: when it was said, where, which words, and the text.
  function alertOf(f) {
    return { id: f.id, key: f.id + "-" + (f.ts || 0), time: clock(f.ts || Date.now(), false), name: f.label || nameOf(f.ch), ch: f.ch,
      words: (f.words || []).join(", "), text: f.text || "" };
  }
  function pushAlert(f) {
    var a = alertOf(f);
    if (!alerted(a.id)) { HITS.push(a.id); if (HITS.length > 500) HITS.shift(); }
    ALERTS = ALERTS.filter(function (x) { return x.id !== a.id; });
    ALERTS.unshift(a);
    if (ALERTS.length > MAXALERTS) ALERTS.length = MAXALERTS;
    alertHooks.forEach(function (fn) { fn(); });
  }
  function dismissAlert(id) {
    ALERTS = id == null ? [] : ALERTS.filter(function (x) { return x.id !== id; });
    alertHooks.forEach(function (fn) { fn(); });
  }
  if (AB.events) AB.events.on(function (f) { if (f && f.t === "kw") pushAlert(f); });

  // heat is the busy-hours map: a label and 24 cells per channel, the opacity following the count (0.08 to 0.98 as the design).
  function heat(sum, channels) {
    var hours = (sum && sum.hours) || {}, max = 0, cells = [];
    channels.forEach(function (c) { (hours[c.id] || []).forEach(function (n) { if (n > max) max = n; }); });
    channels.forEach(function (c) {
      cells.push({ k: "l-" + c.id, lbl: true, text: c.name, title: c.name, style: "" });
      for (var h = 0; h < 24; h++) {
        var n = (hours[c.id] || [])[h] || 0;
        cells.push({ k: c.id + "-" + h, lbl: false, text: "", title: c.name + " · " + h + " h · " + n,
          style: "opacity:" + (0.08 + (max ? n / max : 0) * 0.9).toFixed(2) });
      }
    });
    return cells;
  }

  /* ---------- player ---------- */
  var P = { el: null, id: null, hooks: [] };
  function emit() { P.hooks.forEach(function (fn) { fn(P.id); }); }
  function stop() {
    if (P.el) { try { P.el.pause(); } catch (e) { /* already stopped */ } P.el = null; }
    if (P.id != null) { P.id = null; emit(); }
  }
  function play(id) {
    if (P.id === id) { stop(); return; }
    stop();
    var a = new g.Audio(AB.api.url("recordings/" + id));
    a.onended = a.onerror = function () { if (P.el === a) stop(); };
    P.el = a;
    P.id = id;
    emit();
    var p = a.play();
    if (p && p.catch) p.catch(function () { if (P.el === a) stop(); });
  }
  function download(id) {
    var a = d.createElement("a");
    a.href = AB.api.url("recordings/" + id);
    a.download = "";
    d.body.appendChild(a);
    a.click();
    a.remove();
  }

  AB.activity = { alertOf: alertOf, alerts: function () { return ALERTS.slice(); }, dismissAlert: dismissAlert, alerted: alerted,
    onAlerts: function (fn) { alertHooks.push(fn); }, range: range, rows: rows, heat: heat, aircraft: aircraft, dur: dur, clock: clock, waveform: waveform, play: play, stop: stop, download: download,
    playing: function () { return P.id; }, onPlaying: function (fn) { P.hooks.push(fn); }, PAGE: PAGE, PERIODS: PERIODS };

  /* ---------- Alpine component (local view state) ---------- */
  d.addEventListener("alpine:init", function () {
    // abKeywordAlerts: the banner of transcripts that contain an alert word (shown on Listen and on Activity)
    g.Alpine.data("abKeywordAlerts", function () {
      return {
        list: [],
        init: function () { var self = this; self.list = AB.activity.alerts(); AB.activity.onAlerts(function () { self.list = AB.activity.alerts(); }); },
        dismiss: function (a) { AB.activity.dismissAlert(a.id); },
        clear: function () { AB.activity.dismissAlert(null); },
        open: function (a) { AB.activity.dismissAlert(a.id); AB.app.show("activity"); },
        line: function (a) { void this.$store.app.i18n; return AB.t("kw.line", { time: a.time, name: a.name, words: a.words }); }
      };
    });
    g.Alpine.data("abActivity", function () {
      return {
        channel: "", aircraft: "", side: "", q: "", hasText: false, acSource: false, period: "today", offset: 0, total: 0, items: [], heatCells: [], channels: [], sum: null, heatSum: null, error: "", loaded: false, busy: false,
        playing: null, seq: 0,
        init: function () {
          var self = this;
          AB.app.onTab(function (name) { if (name === "activity") self.reload(false); else AB.activity.stop(); });
          AB.activity.onPlaying(function (id) { self.playing = id; self.items.forEach(function (r) { r.playing = r.id === id; }); });
          AB.channels.onChange(function () { self.syncChannels(); });
          AB.activity.onAlerts(function () { self.items.forEach(function (r) { r.hit = AB.activity.alerted(r.id); }); });
          AB.app.onStatus(function (s) { self.acSource = !!(s && s.watch && s.watch.aircraft_source); });
          this.syncChannels();
        },
        syncChannels: function () {
          var next = AB.channels.cards().map(function (c) { return { id: c.id, name: c.name }; });
          if (JSON.stringify(next) !== JSON.stringify(this.channels)) { this.channels = next; if (this.loaded) this.drawHeat(); }
        },
        // reload asks the server for the page at offset (0 when first is true), then the counters
        reload: function (first) {
          var self = this, now = Date.now(), r = AB.activity.range(self.period, now), seq = ++self.seq;
          if (first) self.offset = 0;
          var q = "limit=" + PAGE + "&offset=" + self.offset + "&from=" + r.from;
          if (self.channel) q += "&channel=" + encodeURIComponent(self.channel);
          if (self.side) q += "&side=" + encodeURIComponent(self.side);
          if (self.aircraft.trim()) q += "&aircraft=" + encodeURIComponent(self.aircraft.trim().slice(0, 16));
          if (self.q.trim()) q += "&q=" + encodeURIComponent(self.q.trim().slice(0, 100));
          if (self.hasText) q += "&has_text=1";
          var tz = -new Date(now).getTimezoneOffset();
          var today = AB.activity.range("today", now).from;
          var sq = "activity/summary?from=" + r.from + "&tz=" + tz + (self.channel ? "&channel=" + encodeURIComponent(self.channel) : "");
          var hq = "activity/summary?from=" + today + "&tz=" + tz;
          self.busy = true;
          Promise.all([AB.api.get("activity?" + q), AB.api.get(sq), self.channel || self.period !== "today" ? AB.api.get(hq) : null]).then(function (res) {
            if (seq !== self.seq) return; // a newer request is on its way
            self.error = "";
            self.total = res[0].total;
            self.items = AB.activity.rows(res[0].items, self.period !== "today", self.playing);
            self.sum = res[1];
            self.heatSum = res[2] || res[1];
            self.loaded = true;
            self.busy = false;
            self.drawHeat();
          }, function (e) {
            if (seq !== self.seq) return;
            self.busy = false;
            self.error = e && e.code === "no_activity_log" ? AB.t("act.no_log") : AB.t("act.err", { msg: (e && e.message) || "" });
          });
        },
        drawHeat: function () { this.heatCells = AB.activity.heat(this.heatSum, this.channels); },
        next: function () { if (this.offset + PAGE < this.total) { this.offset += PAGE; this.reload(false); } },
        prev: function () { if (this.offset > 0) { this.offset = Math.max(0, this.offset - PAGE); this.reload(false); } },
        get hasPrev() { return this.offset > 0; },
        get hasNext() { return this.offset + PAGE < this.total; },
        get range() {
          void this.$store.app.i18n;
          if (!this.total) return AB.t("act.none");
          return AB.t("act.range", { a: this.offset + 1, b: Math.min(this.offset + PAGE, this.total), n: this.total });
        },
        get summaryText() {
          void this.$store.app.i18n;
          var s = this.sum;
          if (!s) return "";
          var key = this.period === "hour" ? "act.summary_hour" : this.period === "week" ? "act.summary_week" : "act.summary_today";
          return AB.t(key, { n: s.total, dur: AB.activity.dur(s.duration_ms) });
        },
        play: function (r) { AB.activity.play(r.id); },
        download: function (r) { AB.activity.download(r.id); }
      };
    });
  });
})(window);

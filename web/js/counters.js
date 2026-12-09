/* Airband UI: the counters card of the Activity tab. The counters are kept forever in tables of their own (they do not
 * follow the retention of the transmission log); the plot kit's period filter (AB.period) chooses what is shown, and
 * each family (totals, per channel, noise floor) is reset on its own, only after RESET is typed. Nothing here is
 * polled: the card loads when the tab is shown, when the period changes and after a reset.
 *
 *   AB.counters.path(range, series)  the API address of a period (pure)
 *   AB.counters.canReset(typed)      true only for the typed word RESET
 *   AB.counters.reset(fam, typed)    POST counters/reset, refused in the page unless typed is RESET
 *   AB.counters.ask(fam)             opens the reset dialog of a family ("all" = every one); also used by Settings >
 *                                    Data and danger zone (the dialog lives outside the tabs for that)
 *   AB.counters.buckets(range)       the steps of the chart of a period: [{t (ms), label}] (pure)
 *   AB.counters.bars(series, range)  the bars of the chart: [{label, n, title}] (pure)
 *   AB.counters.body(c, names)       the totals, the channel rows and the noise boxes of an answer (pure)
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var FAMS = ["totals", "channels", "noise"];
  var CONFIRM = "RESET";
  // the locale keys, written whole so that the translation check finds them
  var FAM_KEYS = { totals: "cnt.fam_totals", channels: "cnt.fam_channels", noise: "cnt.fam_noise" };
  var BOX_KEYS = { transmissions: "cnt.k_transmissions", clips: "cnt.k_clips", audio: "cnt.k_audio", average: "cnt.k_average",
    channels_heard: "cnt.k_channels_heard", emergency: "cnt.k_emergency", transcribed: "cnt.k_transcribed", keyword_hits: "cnt.k_keyword_hits",
    warnings: "cnt.k_warnings", max_rise: "cnt.k_max_rise", above: "cnt.k_above", floor: "cnt.k_floor" };
  var CHART_KEYS = { hour: "cnt.chart_hour", day: "cnt.chart_day", month: "cnt.chart_month" };

  function esc(s) {
    return String(s).replace(/[&<>"']/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]; });
  }
  function pad(n) { return (n < 10 ? "0" : "") + n; }
  function lang() { return AB.i18n && AB.i18n.lang ? AB.i18n.lang() : "en"; }
  function t(k, p) { return AB.t ? AB.t(k, p) : k; }
  function iso(x) { return x.toISOString().replace(/\.\d{3}Z$/, "Z"); }
  function count(n) { return (+n || 0).toLocaleString(lang()); }
  function num1(v) { return (Math.round(v * 10) / 10).toLocaleString(lang(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }); }
  // dur: "4,1 s", "12 min", "3 h 05 min", "2 d 4 h" for a total of milliseconds
  function dur(ms) {
    var s = Math.round((ms || 0) / 1000);
    if (s < 60) return num1((ms || 0) / 1000) + " s";
    var m = Math.round(s / 60);
    if (m < 60) return m + " min";
    var h = Math.floor(m / 60);
    if (h < 48) return h + " h " + pad(m % 60) + " min";
    return Math.floor(h / 24) + " d " + (h % 24) + " h";
  }
  AB.count = AB.count || count; // the period filter writes its numbers with it

  function canReset(typed) { return String(typed == null ? "" : typed).trim() === CONFIRM; }

  // buckets are the steps of the chart: the hours of a day (or of a range of hours), the days of a month (or of a long
  // custom period, at most 62), the months of a year.
  function buckets(r) {
    var out = [], x, i;
    if (r.step === "month") {
      for (i = 0; i < 12; i++) {
        x = new Date(r.from.getFullYear(), r.from.getMonth() + i, 1);
        if (x >= r.to) break;
        out.push({ t: x.getTime(), label: x.toLocaleDateString(lang(), { month: "short" }) });
      }
      return out;
    }
    if (r.step === "day") {
      x = new Date(r.from.getFullYear(), r.from.getMonth(), r.from.getDate());
      while (x < r.to && out.length < 62) {
        out.push({ t: x.getTime(), label: String(x.getDate()) });
        x = new Date(x.getFullYear(), x.getMonth(), x.getDate() + 1);
      }
      return out;
    }
    x = new Date(r.from.getFullYear(), r.from.getMonth(), r.from.getDate(), r.from.getHours());
    while (x < r.to && out.length < 72) {
      out.push({ t: x.getTime(), label: pad(x.getHours()) });
      x = new Date(x.getTime() + 3600000);
    }
    return out;
  }

  // bars put the series (UTC instants of the server's steps) into the buckets of the period: a step belongs to the
  // last bucket that starts at or before it.
  function bars(series, r) {
    var b = buckets(r), n = b.map(function () { return 0; });
    (series || []).forEach(function (p) {
      var at = Date.parse(p.time), i;
      for (i = b.length - 1; i >= 0; i--) if (b[i].t <= at) { n[i] += p.transmissions || 0; break; }
    });
    return b.map(function (x, i) { return { label: x.label, n: n[i], title: x.label + ": " + t("cnt.chart_tip", { n: count(n[i]) }) }; });
  }

  // body: what the card shows of an answer. names(id) gives a channel {name, mhz} (the configured label and frequency).
  function body(c, names) {
    var tot = c.totals || {}, tx = tot.transmissions || 0, rows = [], sum = { tx: 0, clips: 0, ms: 0 }, top = 1;
    (c.channels || []).forEach(function (x) { top = Math.max(top, x.transmissions || 0); });
    (c.channels || []).forEach(function (x) {
      var nm = names(x.id) || {};
      sum.tx += x.transmissions || 0; sum.clips += x.clips || 0; sum.ms += x.audio_ms || 0;
      rows.push({ id: x.id, name: nm.name || x.id, mhz: nm.mhz || "", tx: count(x.transmissions), clips: count(x.clips), audio: dur(x.audio_ms),
        share: Math.round((x.transmissions || 0) / top * 100) });
    });
    var nz = c.noise || {};
    return {
      totals: [
        { v: count(tx), k: "transmissions", cls: "acc" },
        { v: count(tot.clips), k: "clips" },
        { v: dur(tot.audio_ms), k: "audio" },
        { v: tx ? num1(tot.audio_ms / tx / 1000) + " s" : "–", k: "average" },
        { v: count(tot.channels_heard), k: "channels_heard" },
        { v: count(tot.emergency), k: "emergency", cls: tot.emergency ? "bad" : "" },
        { v: count(tot.transcribed), k: "transcribed" },
        { v: count(tot.keyword_hits), k: "keyword_hits" }
      ],
      rows: rows,
      total: { tx: count(sum.tx), clips: count(sum.clips), audio: dur(sum.ms) },
      noise: [
        { v: count(nz.warnings), k: "warnings", cls: nz.warnings ? "bad" : "sub" },
        { v: nz.max_rise_db ? "+" + num1(nz.max_rise_db) + " dB" : "–", k: "max_rise", cls: "sub" },
        { v: dur(nz.above_ms), k: "above", cls: "sub" }
      ].concat((nz.floors || []).map(function (f) { return { v: num1(f.avg_db) + " dB", k: "floor", dev: f.device, cls: "sub" }; }))
    };
  }

  AB.counters = {
    path: function (r, series) {
      return "counters?from=" + encodeURIComponent(iso(r.from)) + "&to=" + encodeURIComponent(iso(r.to)) + (series ? "&series=" + series : "");
    },
    canReset: canReset,
    reset: function (fam, typed) {
      if (!canReset(typed)) return Promise.reject(new Error("type " + CONFIRM));
      return AB.api.post("counters/reset", { family: fam, confirm: CONFIRM });
    },
    buckets: buckets, bars: bars, body: body, dur: dur
  };

  /* ---------- the card ---------- */
  var period = null, cnt = null, seq = 0, dlgFam = "";
  function $(id) { return d.getElementById(id); }
  function when(s) { return s ? new Date(s).toLocaleString(lang(), { dateStyle: "medium", timeStyle: "short" }) : ""; }

  function nameOf(id) {
    var ch = AB.channels && AB.channels.get ? AB.channels.get(id) : null;
    if (!ch) return { name: id };
    return { name: ch.label || id, mhz: ch.freq_hz ? (ch.freq_hz / 1e6).toFixed(3) : "" };
  }

  function box(x) {
    var label = t(BOX_KEYS[x.k], x.k === "floor" ? { dev: x.dev } : undefined);
    return '<div class="counter ' + (x.cls || "") + '"><b>' + esc(x.v) + "</b><span>" + esc(label) + "</span></div>";
  }

  function famHead(fam, since) {
    return '<div class="fam-h"><span class="flabel">' + esc(t(FAM_KEYS[fam])) + '</span><span class="small muted">' + (since ? esc(t("cnt.since", { t: when(since) })) : "") +
      '</span><span class="sp" style="flex:1"></span><button type="button" class="btn sm danger" data-reset="' + fam + '">' + esc(t("cnt.reset")) + "</button></div>";
  }

  function chart(series, r) {
    var b = bars(series, r), n = b.length, W = 1000, H = 160, top = 1, svg, i, bw;
    if (!n) return "";
    b.forEach(function (x) { top = Math.max(top, x.n); });
    bw = W / n;
    svg = '<svg class="cnt-chart" viewBox="0 0 ' + W + " " + H + '" preserveAspectRatio="none" role="img" aria-label="' + esc(t(CHART_KEYS[r.step] || CHART_KEYS.hour)) + '">';
    for (i = 1; i <= 3; i++) svg += '<line x1="0" x2="' + W + '" y1="' + (H - 20 - i * (H - 30) / 3) + '" y2="' + (H - 20 - i * (H - 30) / 3) + '"/>';
    b.forEach(function (x, k) {
      var h = x.n / top * (H - 30);
      svg += '<rect class="bar" x="' + (k * bw + bw * 0.15) + '" y="' + (H - 20 - h) + '" width="' + (bw * 0.7) + '" height="' + Math.max(0, h) + '" rx="2"><title>' + esc(x.title) + "</title></rect>";
      if (n <= 31 || k % Math.ceil(n / 24) === 0) svg += '<text x="' + (k * bw + bw / 2) + '" y="' + (H - 5) + '" text-anchor="middle">' + esc(x.label) + "</text>";
    });
    return '<div class="cnt-chart-wrap"><div class="row small muted"><span>' + esc(t(CHART_KEYS[r.step] || CHART_KEYS.hour)) + '</span><span class="sp" style="flex:1"></span><span>' +
      esc(t("cnt.chart_max", { n: count(top) })) + "</span></div>" + svg + "</svg></div>";
  }

  // note says why a period shows nothing, or that its hours are only known as whole days.
  function note(c, r) {
    var now = new Date(), since = c.since && c.since.totals;
    if (r.from > now) return t("cnt.note_future");
    if (!c.start || r.to <= new Date(c.start)) return t("cnt.note_before");
    if (since && r.to <= new Date(since)) return t("cnt.note_reset");
    var mid = function (x) { return x.getHours() === 0 && x.getMinutes() === 0; };
    if (c.hourly_since && r.from < new Date(c.hourly_since) && (!mid(r.from) || !mid(r.to))) return t("cnt.note_hourly", { t: when(c.hourly_since) });
    return "";
  }

  function draw(c, r) {
    cnt = c;
    var s = c.since || {}, first = s[FAMS[0]], same = FAMS.every(function (f) { return s[f] === first; }), v = body(c, nameOf), n = note(c, r), h;
    $("cntSince").textContent = !c.start ? t("cnt.never") : same && first && first !== c.start ? t("cnt.all_reset", { t: when(first) }) : t("cnt.counting_since", { t: when(c.start) });
    $("cntShowing").innerHTML = esc(t("cnt.showing")) + " <b>" + esc(r.label) + "</b>" + (n ? ' · <span class="warn-text">' + esc(n) + "</span>" : "");
    h = famHead("totals", s.totals) + '<div class="counters">' + v.totals.map(box).join("") + "</div>" + chart(c.series, r);
    h += famHead("channels", s.channels);
    if (!v.rows.length) h += '<p class="small muted">' + esc(t("cnt.empty")) + "</p>";
    else {
      h += '<div class="tbl-wrap"><table><thead><tr><th>' + esc(t("cnt.th_channel")) + "</th><th>" + esc(t("cnt.th_freq")) + "</th><th>" + esc(t(BOX_KEYS.transmissions)) +
        "</th><th>" + esc(t(BOX_KEYS.clips)) + "</th><th>" + esc(t("cnt.th_audio")) + "</th><th>" + esc(t("cnt.th_share")) + "</th></tr></thead><tbody>" +
        v.rows.map(function (x) {
          return "<tr><td>" + esc(x.name) + '</td><td class="num">' + esc(x.mhz) + '</td><td class="num">' + esc(x.tx) + '</td><td class="num">' + esc(x.clips) +
            '</td><td class="num">' + esc(x.audio) + '</td><td><div class="meter cnt-share"><i style="width:' + x.share + '%"></i></div></td></tr>';
        }).join("") + "<tr><td><b>" + esc(t("cnt.total")) + '</b></td><td></td><td class="num"><b>' + esc(v.total.tx) + '</b></td><td class="num"><b>' + esc(v.total.clips) +
        '</b></td><td class="num"><b>' + esc(v.total.audio) + "</b></td><td></td></tr></tbody></table></div>";
    }
    h += famHead("noise", s.noise) + '<div class="counters">' + v.noise.map(box).join("") + "</div>";
    $("cntBody").innerHTML = h;
  }

  function load() {
    if (!period) return;
    var r = period.range(), my = ++seq;
    AB.api.get(AB.counters.path(r, r.step)).then(function (c) {
      if (my !== seq) return; // a newer period is on its way
      $("cntErr").hidden = true;
      draw(c, r);
    }, function (e) {
      if (my !== seq) return;
      $("cntErr").hidden = false;
      $("cntErr").textContent = e && e.code === "no_counters" ? t("cnt.none") : t("cnt.err", { msg: (e && e.message) || "" });
    });
  }

  function setup() {
    if (period || !AB.period || !$("cntPeriod")) return;
    period = AB.period.mount($("cntPeriod"), {
      key: "ab-activity-period",
      start: function () { return cnt && cnt.start ? new Date(cnt.start) : null; },
      series: function (from, to, step) {
        return AB.api.get(AB.counters.path({ from: from, to: to }, step)).then(function (c) {
          return (c.series || []).map(function (x) { return { time: x.time, n: x.transmissions }; });
        });
      },
      onChange: load
    });
    wire();
  }

  function toast(text) {
    var el = d.createElement("div");
    el.className = "toast";
    el.setAttribute("role", "status");
    el.textContent = text;
    d.body.appendChild(el);
    g.setTimeout(function () { el.remove(); }, 4000);
  }

  // the reset dialog: the button stays off until RESET is typed
  function ask(fam) {
    wireDialog();
    var all = fam === "all", name = all ? "" : t(FAM_KEYS[fam]);
    dlgFam = fam;
    $("cntDlgTitle").textContent = all ? t("cnt.dlg_title_all") : t("cnt.dlg_title", { f: name });
    $("cntDlgBody").textContent = t("cnt.dlg_body", { what: all ? t("cnt.dlg_what_all") : t("cnt.dlg_what", { f: name }) });
    $("cntDlgYes").textContent = all ? t("cnt.dlg_yes_all") : t("cnt.dlg_yes", { f: name });
    $("cntDlgType").value = "";
    $("cntDlgYes").disabled = true;
    $("cntDlg").showModal();
    $("cntDlgType").focus();
  }

  var dialogWired = false;
  function wireDialog() {
    if (dialogWired || !$("cntDlg")) return;
    dialogWired = true;
    $("cntDlgType").addEventListener("input", function () { $("cntDlgYes").disabled = !canReset(this.value); });
    $("cntDlgNo").addEventListener("click", function () { $("cntDlg").close(); });
    $("cntDlgYes").addEventListener("click", function () {
      var b = this;
      b.disabled = true;
      AB.counters.reset(dlgFam, $("cntDlgType").value).then(function () {
        $("cntDlg").close();
        toast(t("cnt.done"));
        if (period) { period.redraw(); load(); }
      }, function () { b.disabled = false; toast(t("cnt.failed")); });
    });
  }

  function wire() {
    wireDialog();
    $("cntCard").addEventListener("click", function (ev) {
      var b = ev.target.closest("[data-reset]");
      if (b) ask(b.getAttribute("data-reset"));
    });
  }

  AB.counters.ask = ask;

  d.addEventListener("DOMContentLoaded", function () {
    if (!AB.app || !AB.app.onTab) return;
    AB.app.onTab(function (name) {
      if (name !== "activity") return;
      setup();
      load();
    });
  });
})(window);

/* Airband UI: nearby-airport suggestions (GET suggest), the "Suggest nearby airports" panel of the Channels tab, also
 * opened by step 2 of the first-use assistant.
 *
 * The position is the station's (the configuration's "station", else the host's). Without one the panel asks for it
 * and saves it in the configuration. The nearest airport's tower, ground, delivery, ATIS, approach and information
 * frequencies come checked (unless a channel already has them), so the operator adds them with one click.
 *
 *   AB.suggest.view(body)             GET suggest -> {located, from, km, date, airports: [{ident, name, dist, rows}], count}
 *   AB.suggest.checked(view)          the checked rows, in order
 *   AB.suggest.channels(view, used)   the checked rows as API channel objects (label "SBGR TWR", 8.33 spacing, area)
 *   AB.suggest.parsePos(text)         "-23.43, -46.47" or "-23,43 -46,47" -> {lat, lon}, or null
 *   AB.suggest.open()                 shows the Channels tab with the panel open (the assistant's button)
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;

  function view(body) {
    var b = body || {}, def = b.default_groups || [], first = true, count = 0;
    var airports = (b.airports || []).map(function (a) {
      var rows = (a.freqs || []).map(function (f) {
        var on = first && !f.channel && def.indexOf(f.group) >= 0;
        if (on) count++;
        return { key: a.ident + ":" + f.kind + ":" + f.freq_hz, kind: f.kind, group: f.group, label: f.label || "",
          mhz: f.mhz, hz: f.freq_hz, spacing: f.spacing, channel: f.channel || "", on: on,
          mhzText: AB.freq.mhz(f.freq_hz, f.spacing === "8.33k" ? 4 : 3) };
      });
      first = false;
      return { ident: a.ident, name: a.name, lat: a.lat, lon: a.lon, km: a.dist_km,
        dist: (Math.round(a.dist_km * 10) / 10).toString().replace(".", ",") + " km", rows: rows };
    });
    return { located: !!b.located, from: b.from || "", lat: b.lat, lon: b.lon, km: b.km || 0, date: b.date || "",
      airports: airports, count: count };
  }

  function checked(v) {
    var out = [];
    ((v && v.airports) || []).forEach(function (a) {
      a.rows.forEach(function (r) { if (r.on && !r.channel) out.push({ a: a, r: r }); });
    });
    return out;
  }

  // channels: one channel per checked row; the airport's position becomes the channel's area ("aircraft nearby"),
  // the same frequency twice (TWR and A/D on 118.000) is added once.
  function channels(v, used) {
    var ids = (used || []).slice(), seen = {}, out = [];
    checked(v).forEach(function (x) {
      if (seen[x.r.hz]) return;
      seen[x.r.hz] = true;
      var ch = AB.channels.buildChannel({ freq: x.r.mhz, name: x.a.ident + " " + x.r.kind, mode: "am", sq: "auto",
        lat: String(x.a.lat), lon: String(x.a.lon), radius: "" }, null, ids);
      if (!ch) return;
      ids.push(ch.id);
      out.push(ch);
    });
    return out;
  }

  function parsePos(text) {
    var s = String(text == null ? "" : text).trim();
    if (!s) return null;
    // "lat, lon" with "." decimals, or "lat lon" / "lat; lon" with "," decimals
    var parts = /;/.test(s) ? s.split(";") : (/,\s*-?\d/.test(s) && s.split(",").length === 2 ? s.split(",") : s.split(/\s+/));
    if (parts.length !== 2) return null;
    var n = parts.map(function (p) { var t = p.trim().replace(",", "."); return t === "" || !/^-?\d+(\.\d+)?$/.test(t) ? NaN : Number(t); });
    if (!isFinite(n[0]) || !isFinite(n[1]) || n[0] < -90 || n[0] > 90 || n[1] < -180 || n[1] > 180) return null;
    return { lat: n[0], lon: n[1] };
  }

  function open() { g.dispatchEvent(new g.CustomEvent("ab:suggest")); }

  AB.suggest = { view: view, checked: checked, channels: channels, parsePos: parsePos, open: open, RADII: [25, 50, 100, 150] };

  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abSuggest", function () {
      return {
        open: false, busy: false, err: "", msg: "", v: null, pos: "", km: 50, askPos: false, radii: AB.suggest.RADII,
        show: function () {
          this.open = true; this.msg = ""; this.err = "";
          if (AB.app.tab() !== "channels") AB.app.show("channels");
          this.load();
        },
        close: function () { this.open = false; this.askPos = false; },
        load: function () {
          var self = this;
          self.busy = true; self.err = "";
          return AB.api.get("suggest?km=" + encodeURIComponent(self.km)).then(function (b) {
            self.busy = false;
            self.v = AB.suggest.view(b);
            if (self.v.located) self.pos = self.v.lat + ", " + self.v.lon;
            self.askPos = !self.v.located;
          }, function (e) { self.busy = false; self.err = AB.config.message(e) || AB.t("sug.failed"); });
        },
        get count() { void this.v; return AB.suggest.checked(this.v).length; },
        get where() {
          void this.$store.app.i18n;
          var v = this.v;
          if (!v || !v.located) return "";
          return AB.t(v.from === "host" ? "sug.from_host" : "sug.from_station", { km: v.km });
        },
        // usePos saves the typed position as the station (so the assistant and later visits use it) and lists again
        usePos: function () {
          var self = this, p = AB.suggest.parsePos(self.pos);
          if (!p) { self.err = AB.t("sug.bad_pos"); return; }
          self.busy = true; self.err = "";
          AB.config.update(function (c) { c.station = { lat: p.lat, lon: p.lon }; if (self.km !== 50) c.station.radius_km = self.km; })
            .then(function () { self.busy = false; return self.load(); }, function (e) { self.busy = false; self.err = AB.config.message(e); });
        },
        add: function () {
          var self = this, list = AB.suggest.channels(self.v, AB.channels.cards().map(function (c) { return c.id; }));
          if (!list.length) return;
          self.busy = true; self.err = "";
          var done = 0, chain = Promise.resolve();
          list.forEach(function (ch) { chain = chain.then(function () { return AB.api.post("channels", ch).then(function () { done++; }); }); });
          chain.then(null, function (e) { self.err = AB.config.message(e); }).then(function () {
            return AB.channels.reload();
          }).then(function () {
            self.busy = false;
            self.msg = AB.t(done === 1 ? "sug.added_one" : "sug.added", { n: done });
            if (!self.err) self.load();
          });
        }
      };
    });
  });
})(window);

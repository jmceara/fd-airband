/* Airband UI: Settings → "Copy to another machine": download the channels and settings as one JSON file and load such a
 * file (GET export, POST import/config).
 *
 * The import is always a dry run first: the file is read here, sent with apply=false, and what it would add, change and
 * leave out is shown; only "Apply" sends it again with apply=true. "Replace" asks for a confirmation. The file never
 * carries a secret, a pipe output or a program path (the receiver refuses them anyway); outputs arrive switched off.
 *
 *   AB.portable.query(sections, mode, apply)   the import's query string
 *   AB.portable.counts(report)                 {added, updated, unchanged, skipped, notes}
 *   AB.portable.fileName(date)                 "airband-config-2026-12-03.json"
 *   AB.portable.check(doc)                     "" when doc looks like a portable document, else an i18n key
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var SECTIONS = ["channels", "devices", "settings", "outputs"];

  function query(sections, mode, apply) {
    var q = [];
    if (apply) q.push("apply=true");
    if (mode === "replace") q.push("mode=replace");
    var s = (sections || []).filter(function (x) { return SECTIONS.indexOf(x) >= 0; });
    if (s.length) q.push("sections=" + s.join(","));
    return q.length ? "?" + q.join("&") : "";
  }
  function counts(r) {
    r = r || {};
    return { added: (r.added || []).length, updated: (r.updated || []).length, unchanged: (r.unchanged || []).length,
      skipped: (r.skipped || []).length, notes: (r.notes || []).length };
  }
  function two(n) { return (n < 10 ? "0" : "") + n; }
  function fileName(dt) {
    dt = dt || new Date();
    return "airband-config-" + dt.getFullYear() + "-" + two(dt.getMonth() + 1) + "-" + two(dt.getDate()) + ".json";
  }
  function check(doc) {
    if (!doc || typeof doc !== "object" || doc.format !== "airband-config") return "set.port_err_format";
    if (!(doc.version >= 1)) return "set.port_err_format";
    if (doc.version > 1) return "set.port_err_version";
    return "";
  }
  AB.portable = { query: query, counts: counts, fileName: fileName, check: check, SECTIONS: SECTIONS };

  function csvName(dt) { return fileName(dt).replace("airband-config-", "airband-channels-").replace(/\.json$/, ".csv"); }
  function download(name, text, type) {
    var blob = new g.Blob([text], { type: type || "application/json" });
    var a = d.createElement("a");
    a.href = g.URL.createObjectURL(blob);
    a.download = name;
    d.body.appendChild(a);
    a.click();
    d.body.removeChild(a);
    g.setTimeout(function () { g.URL.revokeObjectURL(a.href); }, 1000);
  }
  function picked(on) { return SECTIONS.filter(function (s) { return on[s]; }); }

  function register(Alpine) {
    Alpine.data("abPortable", function () {
      return {
        exp: { channels: true, settings: true, outputs: true, devices: false },
        imp: { channels: true, settings: true, outputs: true, devices: false }, mode: "merge",
        busy: false, err: "", msg: "", doc: null, name: "", report: null, csvText: null,
        get summary() {
          void this.$store.app.i18n;
          return this.report ? AB.t("set.port_summary", AB.portable.counts(this.report)) : "";
        },
        get notes() { return this.report && this.report.notes ? this.report.notes.slice(0, 12).map(function (n) { return n.path + ": " + n.msg; }) : []; },
        get none() { return !picked(this.exp).length; },
        get noneImp() { return !picked(this.imp).length; },
        get canApply() { return !!this.report && this.report.changed && !this.busy; },
        doExport: function () {
          var self = this;
          if (self.busy || self.none) return;
          self.err = ""; self.msg = ""; self.busy = true;
          AB.api.get("export" + query(picked(self.exp))).then(function (doc) {
            download(fileName(), JSON.stringify(doc, null, 2) + "\n");
            self.msg = AB.t("set.port_exported");
          }).then(null, function (e) { self.err = AB.t("set.port_err", { msg: (e && e.message) || "" }); }).then(function () { self.busy = false; });
        },
        pick: function () { this.$refs.file.click(); },
        // the channel list as a spreadsheet file (frequency, name, mode, spacing, priority, squelch)
        doExportCsv: function () {
          var self = this;
          if (self.busy) return;
          self.err = ""; self.msg = ""; self.busy = true;
          AB.api.getText("export?format=csv").then(function (text) {
            download(csvName(), text, "text/csv");
            self.msg = AB.t("set.port_exported");
          }).then(null, function (e) { self.err = AB.t("set.port_err", { msg: (e && e.message) || "" }); }).then(function () { self.busy = false; });
        },
        cancel: function () { this.doc = null; this.report = null; this.name = ""; this.err = ""; },
        // preview reads the file and asks for a dry run: nothing is saved
        load: function (ev) {
          var self = this, file = ev.target.files && ev.target.files[0];
          ev.target.value = "";
          if (!file) return;
          self.cancel(); self.msg = "";
          if (/\.csv$/i.test(file.name) || file.type === "text/csv") { self.csvText = null; return file.text().then(function (text) { self.csvText = text; self.name = file.name; self.doc = { format: "airband-config", version: 1, sections: ["channels"] }; self.imp = { channels: true, settings: false, outputs: false, devices: false }; return self.preview(); }).then(null, function (e) { self.err = AB.t("set.port_err", { msg: (e && e.message) || "" }); }); }
          self.csvText = null;
          file.text().then(function (text) {
            var doc;
            try { doc = JSON.parse(text); } catch (e) { self.err = AB.t("set.port_err_json"); return null; }
            var bad = check(doc);
            if (bad) { self.err = AB.t(bad); return null; }
            self.doc = doc; self.name = file.name;
            // sections the file does not hold cannot be ticked
            SECTIONS.forEach(function (s) { self.imp[s] = (doc.sections || []).indexOf(s) >= 0 && s !== "devices"; });
            return self.preview();
          }).then(null, function (e) { self.err = AB.t("set.port_err", { msg: (e && e.message) || "" }); });
        },
        // send posts the file to the dry run or the real import: JSON to import/config, a CSV to import/channels-csv
        send: function (apply) {
          var q = query(picked(this.imp), this.mode, apply);
          if (this.csvText != null) return AB.api.postText("import/channels-csv" + q.replace(/[?&]sections=[^&]*/, "").replace(/^&/, "?"), this.csvText);
          return AB.api.post("import/config" + q, this.doc);
        },
        has: function (s) { return !!this.doc && (this.doc.sections || []).indexOf(s) >= 0; },
        preview: function () {
          var self = this;
          if (!self.doc || self.noneImp) { self.report = null; return Promise.resolve(); }
          self.busy = true; self.err = "";
          return self.send(false).then(function (r) {
            self.report = r.report;
          }, function (e) { self.report = null; self.err = AB.t("set.port_err", { msg: e && e.fields && e.fields.length ? e.fields.map(function (x) { return x.msg; }).join("; ") : (e && e.message) || "" }); })
            .then(function () { self.busy = false; });
        },
        apply: function () {
          var self = this;
          if (!self.canApply) return;
          if (self.mode === "replace" && !g.confirm(AB.t("set.port_confirm_replace"))) return;
          self.busy = true; self.err = "";
          self.send(true).then(function () {
            self.msg = AB.t("set.port_done", AB.portable.counts(self.report));
            self.cancel();
            if (AB.channels) AB.channels.reload();
            d.dispatchEvent(new g.CustomEvent("ab:config-changed")); // Settings shows the new values
          }, function (e) {
            self.err = e && e.status === 409 ? AB.t("set.port_nothing") : AB.t("set.port_err", { msg: (e && e.message) || "" });
          }).then(function () { self.busy = false; });
        }
      };
    });
  }
  d.addEventListener("alpine:init", function () { register(g.Alpine); });
})(window);

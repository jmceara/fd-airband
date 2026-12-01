/* Airband UI: frequency input grammar, the browser twin of fd-airband/freq.
 *
 * Both parsers are tested against the same table (freq/testdata/cases.json), so they cannot drift apart.
 *
 *   AB.freq.parse(text)          {hz, d833, spacing}  or  {err: "syntax" | "range"}
 *   AB.freq.format(hz, spacing)  "118.050 MHz", "118.005 (8.33)" (Go's Format, '.' decimal)
 *   AB.freq.designator833(hz)    "118.010" or null
 *   AB.freq.inAirband(hz)        108-137 MHz
 *   AB.freq.gridProblem(text)    true when a bare MHz value is neither a 25 kHz nor an 8.33 kHz channel (the design's
 *                                "not a valid channel" error: 118.12 for example)
 *   AB.freq.mhz(hz, digits)      "118,050" in pt/es, "118.050" in en: what the cards and the table show
 *
 * Integer arithmetic only (BigInt for the scaling), so 118.1 MHz is exactly 118100000 Hz.
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var AIRBAND_MIN = 108000000, AIRBAND_MAX = 137000000, MAX_HZ = 6000000000;
  var BAND_MIN_KHZ = 118000, BAND_MAX_KHZ = 137000;
  // the offset of the real channel from the start of its 25 kHz block, by the offset of its designator (Annex 10 Vol V)
  var OFFSETS = { 5: 0, 10: 8333, 15: 16667 };

  function designatorToHz(kHz) {
    if (kHz < BAND_MIN_KHZ || kHz >= BAND_MAX_KHZ) return null;
    var off = OFFSETS[kHz % 25];
    if (off === undefined) return null;
    return (kHz - kHz % 25) * 1000 + off;
  }

  function designator833(hz) {
    var kf = Math.floor(hz / 1000);
    if (hz < BAND_MIN_KHZ * 1000 - 50 || hz >= BAND_MAX_KHZ * 1000) return null;
    var blocks = [kf - kf % 25, kf - kf % 25 + 25];
    for (var i = 0; i < blocks.length; i++) {
      for (var off in OFFSETS) {
        var d = Math.abs(hz - (blocks[i] * 1000 + OFFSETS[off]));
        if (d <= 50) return khz3(blocks[i] + Number(off));
      }
    }
    return null;
  }
  function khz3(k) {
    var r = k % 1000;
    return Math.floor(k / 1000) + "." + (r < 10 ? "00" : r < 100 ? "0" : "") + r;
  }

  function splitDecimal(num) {
    if (num === "") return null;
    var seps = num.split(/[.,]/).length - 1;
    if (seps > 1) return null;
    if (seps === 0) return [num, ""];
    var n = num.search(/[.,]/), ip = num.slice(0, n), fp = num.slice(n + 1);
    if (ip === "" && fp === "") return null;
    return [ip === "" ? "0" : ip, fp];
  }

  // scale: (ip.fp * mult) rounded to the nearest Hz, as Go's scale(); null when out of range.
  function scale(ip, fp, mult) {
    if (ip.length > 12 || fp.length > 9) return null;
    var I = BigInt(ip), F = fp === "" ? 0n : BigInt(fp), den = BigInt("1" + "0".repeat(fp.length)), M = BigInt(mult);
    if (I > BigInt(MAX_HZ)) return null;
    return I * M + (F * M + den / 2n) / den;
  }

  function parse(text) {
    var s = String(text == null ? "" : text).split(/\s+/).join("").toLowerCase();
    if (s === "") return { err: "syntax" };
    var i = 0;
    while (i < s.length && /[0-9.,]/.test(s.charAt(i))) i++;
    var num = s.slice(0, i), unit = s.slice(i);
    var sp = splitDecimal(num);
    if (!sp) return { err: "syntax" };
    var mult, isMHz = false;
    switch (unit) {
      case "hz": mult = 1; break;
      case "k": case "khz": mult = 1000; break;
      case "m": case "mhz": mult = 1000000; isMHz = true; break;
      case "g": case "ghz": mult = 1000000000; break;
      case "": {
        var len = sp[0].replace(/^0+/, "").length;
        if (len <= 3) { mult = 1000000; isMHz = true; } else if (len <= 6) mult = 1000; else mult = 1;
        break;
      }
      default: return { err: "syntax" };
    }
    var v = scale(sp[0], sp[1], mult);
    if (v === null) return { err: "range" };
    if (v <= 0n || v > BigInt(MAX_HZ)) return { err: "range" };
    var hz = Number(v);
    if (isMHz && sp[1].length === 3) {
      var real = designatorToHz(Math.floor(hz / 1000));
      if (real !== null) return { hz: real, d833: true, spacing: "8.33k" };
    }
    return { hz: hz, d833: false, spacing: "25k" };
  }

  function trimZeros(s) {
    return s.indexOf(".") >= 0 ? s.replace(/0+$/, "").replace(/\.$/, "") : s;
  }
  function pad(n, w) { var s = String(n); while (s.length < w) s = "0" + s; return s; }

  function format(hz, spacing) {
    if (spacing === "8.33k") {
      var d = designator833(hz);
      if (d) return d + " (8.33)";
    }
    if (hz >= 1e9) return trimZeros((hz / 1e9).toFixed(6)) + " GHz";
    if (hz >= 1e6) {
      if (hz % 1000 !== 0) return trimZeros(Math.floor(hz / 1e6) + "." + pad(hz % 1e6, 6)) + " MHz";
      return Math.floor(hz / 1e6) + "." + pad(Math.floor(hz % 1e6 / 1000), 3) + " MHz";
    }
    if (hz >= 1000) return trimZeros((hz / 1e3).toFixed(3)) + " kHz";
    return hz + " Hz";
  }

  function inAirband(hz) { return hz >= AIRBAND_MIN && hz <= AIRBAND_MAX; }

  // gridProblem mirrors the design: a value typed in MHz whose kHz part is a multiple of 5 but sits on neither the 25 kHz
  // grid nor an 8.33 designator ("118.12") is refused. Other spellings (explicit kHz or Hz) are taken literally.
  function gridProblem(text) {
    var r = parse(text);
    if (r.err || r.d833) return false;
    var s = String(text).split(/\s+/).join("").toLowerCase();
    var m = /^(\d*[.,]?\d*)(mhz|m)?$/.exec(s);
    if (!m || !m[1] || !/\d/.test(m[1])) return false;
    var v = parseFloat(m[1].replace(",", "."));
    if (!m[2] && v >= 1000) return false;
    var khz = Math.round(v * 1000);
    return khz % 25 !== 0 && khz % 5 === 0 && r.hz >= BAND_MIN_KHZ * 1000 && r.hz < BAND_MAX_KHZ * 1000;
  }

  // mhz: the number the cards and the table show: 3 decimals, the decimal mark of the language.
  function mhz(hz, digits) {
    var s = (hz / 1e6).toFixed(digits == null ? 3 : digits);
    var lang = AB.i18n && AB.i18n.lang ? AB.i18n.lang() : "en";
    return lang === "en" ? s : s.replace(".", ",");
  }

  AB.freq = { parse: parse, format: format, designator833: designator833, inAirband: inAirband, gridProblem: gridProblem, mhz: mhz };
})(typeof window !== "undefined" ? window : globalThis);

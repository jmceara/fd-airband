/* Airband UI: the browser mixer's audio core and its AudioWorklet processor.
 *
 * This file is loaded twice: as a normal script (it exposes ABAudioCore, which mixer.js uses on a browser that has no
 * AudioWorklet, such as a page served over plain http) and as the worklet module (audioWorklet.addModule), where it also
 * registers the "ab-mixer" processor. The worklet scope has no window, no AB and no DOM: nothing here may touch them.
 *
 * What the core does with the frames of ws/audio:
 *   - parses the 16-byte header (version, codec, chIdx, seq, rate/100, flags, ADPCM predictor and index);
 *   - decodes IMA-ADPCM (the table and the update are the IMA recommended practice, as fd-airband/audio/adpcm.go) or
 *     PCM16, into a per-channel ring buffer at the channel's own rate (8 or 16 kHz);
 *   - plays every channel with a linear-interpolation resampler to the audio context rate, a short pre-buffer when a
 *     transmission starts, and silence (then a new pre-buffer) when the ring runs dry;
 *   - mixes the channels to stereo: volume, balance, solo (a gain of 0 for the others), and priority ducking (while a
 *     priority channel is heard the others are lowered by duckDb, with a fast attack and a slow release).
 *
 * Messages to the processor (and to Core.handle): {t:"frame", buf}, {t:"map", ch:{id:idx}}, {t:"set", id, gain, pan,
 * prio}, {t:"duck", db}, {t:"master", gain}, {t:"drop", id}, {t:"clear"}.
 */
(function (g) {
  "use strict";

  var STEP = [
    7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
    50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143, 157, 173, 190, 209, 230, 253, 279, 307,
    337, 371, 408, 449, 494, 544, 598, 658, 724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
    2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
    15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767
  ];
  var INDEX = [-1, -1, -1, -1, 2, 4, 6, 8];
  var HEADER = 16;
  var CODEC_ADPCM = 1, CODEC_PCM16 = 2;
  var FLAG_OPEN = 1, FLAG_FIRST = 2;

  // parseFrame reads the header of one ws/audio frame. null when the frame is not one we understand.
  function parseFrame(buf) {
    if (!buf || buf.byteLength < HEADER) return null;
    var v = new DataView(buf);
    if (v.getUint8(0) !== 1) return null;
    var codec = v.getUint8(1);
    if (codec !== CODEC_ADPCM && codec !== CODEC_PCM16) return null;
    var payload = new Uint8Array(buf, HEADER);
    return {
      codec: codec, idx: v.getUint16(2, true), seq: v.getUint32(4, true), rate: v.getUint16(8, true) * 100,
      open: (v.getUint8(10) & FLAG_OPEN) !== 0, first: (v.getUint8(10) & FLAG_FIRST) !== 0,
      pred: v.getInt16(12, true), index: Math.min(88, v.getUint8(14)),
      payload: payload, n: codec === CODEC_ADPCM ? payload.length * 2 : payload.length >> 1
    };
  }

  // decode turns a parsed frame into float samples (-1..1). The header carries the codec state, so every frame
  // decodes on its own.
  function decode(f) {
    var out = new Float32Array(f.n), i;
    if (f.codec === CODEC_PCM16) {
      var dv = new DataView(f.payload.buffer, f.payload.byteOffset, f.payload.byteLength);
      for (i = 0; i < f.n; i++) out[i] = dv.getInt16(i * 2, true) / 32768;
      return out;
    }
    var pred = f.pred, idx = f.index;
    for (i = 0; i < f.n; i++) {
      var b = f.payload[i >> 1], code = (i & 1) ? b >> 4 : b & 15, step = STEP[idx];
      var diff = step >> 3;
      if (code & 4) diff += step;
      if (code & 2) diff += step >> 1;
      if (code & 1) diff += step >> 2;
      pred += (code & 8) ? -diff : diff;
      pred = pred > 32767 ? 32767 : pred < -32768 ? -32768 : pred;
      idx += INDEX[code & 7];
      idx = idx < 0 ? 0 : idx > 88 ? 88 : idx;
      out[i] = pred / 32768;
    }
    return out;
  }

  var PREBUFFER_S = 0.08;   // audio queued before a transmission starts to play (absorbs network jitter)
  var MAX_QUEUE_S = 1.2;    // beyond this the oldest audio is skipped: latency beats completeness
  var HOLD_S = 0.4;         // a priority channel keeps ducking the others this long after its audio ends

  // Voice is one channel's ring buffer and resampler.
  function Voice(id) {
    this.id = id;
    this.rate = 0;
    this.buf = null;
    this.w = 0;       // samples written (absolute)
    this.r = 0;       // read position (absolute, fractional)
    this.primed = false;
    this.gain = 1; this.pan = 0; this.prio = false;
    this.curG = 0; this.curL = 1; this.curR = 1; // smoothed values, so a change never clicks
    this.holdLeft = 0;
  }
  Voice.prototype.push = function (samples, rate) {
    if (rate !== this.rate) { // first frame, or the channel changed its rate: start over
      this.rate = rate;
      this.buf = new Float32Array(Math.ceil(rate * (MAX_QUEUE_S + 0.8)));
      this.w = 0; this.r = 0; this.primed = false;
    }
    var cap = this.buf.length;
    for (var i = 0; i < samples.length; i++) this.buf[(this.w + i) % cap] = samples[i];
    this.w += samples.length;
    var over = this.w - this.r - this.rate * MAX_QUEUE_S;
    if (over > 0) this.r += over; // skip the oldest audio
  };
  Voice.prototype.queued = function () { return this.rate ? Math.max(0, this.w - this.r) : 0; };
  Voice.prototype.playing = function () { return this.primed && this.queued() > 1; };

  function panGains(pan) {
    pan = Math.max(-1, Math.min(1, +pan || 0));
    return [Math.min(1, 1 - pan), Math.min(1, 1 + pan)];
  }

  function Core(sampleRate) {
    this.sr = sampleRate || 48000;
    this.voices = {};   // id -> Voice
    this.byIdx = {};    // chIdx -> id
    this.duckDb = 12;
    this.master = 0.9;
    this.duck = 1;      // smoothed ducking gain of the non-priority channels
    this.frames = 0; this.dropped = 0;
  }
  Core.prototype.voice = function (id) {
    return this.voices[id] || (this.voices[id] = new Voice(id));
  };
  Core.prototype.handle = function (m) {
    if (!m) return;
    var id;
    switch (m.t) {
      case "frame": this.onFrame(m.buf); break;
      case "map":
        this.byIdx = {};
        for (id in m.ch) this.byIdx[m.ch[id]] = id;
        break;
      case "set": {
        var v = this.voice(m.id);
        if (m.gain != null) v.gain = m.gain;
        if (m.pan != null) v.pan = m.pan;
        if (m.prio != null) v.prio = !!m.prio;
        break;
      }
      case "duck": this.duckDb = Math.max(0, +m.db || 0); break;
      case "master": this.master = Math.max(0, +m.gain || 0); break;
      case "drop": delete this.voices[m.id]; break;
      case "clear": this.voices = {}; this.byIdx = {}; break;
    }
  };
  Core.prototype.onFrame = function (buf) {
    var f = parseFrame(buf);
    if (!f) { this.dropped++; return; }
    var id = this.byIdx[f.idx];
    if (id === undefined || !f.rate) { this.dropped++; return; }
    var v = this.voice(id);
    if (f.first && !v.playing()) v.primed = false; // a new transmission: pre-buffer again
    v.push(decode(f), f.rate);
    this.frames++;
  };

  // process fills outL and outR (same length) with the next block.
  Core.prototype.process = function (outL, outR) {
    var n = outL.length, i, id, v, k;
    for (i = 0; i < n; i++) { outL[i] = 0; outR[i] = 0; }
    var prioNow = false, list = [];
    for (id in this.voices) {
      v = this.voices[id];
      if (!v.rate) continue;
      if (!v.primed && v.queued() >= v.rate * PREBUFFER_S) v.primed = true;
      if (v.primed && v.queued() <= 1) v.primed = false; // ran dry
      if (v.playing()) { v.holdLeft = HOLD_S; if (v.prio) prioNow = true; }
      else if (v.holdLeft > 0) { v.holdLeft -= n / this.sr; if (v.prio && v.holdLeft > 0) prioNow = true; }
      list.push(v);
    }
    var duckTarget = prioNow ? Math.pow(10, -this.duckDb / 20) : 1;
    // fast attack (~20 ms), slow release (~400 ms), per block
    var tc = duckTarget < this.duck ? 0.02 : 0.4;
    var a = 1 - Math.exp(-(n / this.sr) / tc);
    var duckStart = this.duck;
    this.duck += (duckTarget - this.duck) * a;
    for (k = 0; k < list.length; k++) {
      v = list[k];
      if (!v.playing()) continue;
      var pg = panGains(v.pan);
      var g0 = v.curG, l0 = v.curL, r0 = v.curR;
      var dk0 = v.prio ? 1 : duckStart, dk1 = v.prio ? 1 : this.duck;
      var g1 = v.gain * this.master, l1 = pg[0], r1 = pg[1];
      var step = v.rate / this.sr, pos = v.r, cap = v.buf.length;
      for (i = 0; i < n; i++) {
        var i0 = Math.floor(pos);
        if (i0 + 1 >= v.w) { v.primed = false; pos = Math.max(pos, v.w - 1); break; } // underrun: silence, pre-buffer again
        var fr = pos - i0;
        var s = v.buf[i0 % cap] * (1 - fr) + v.buf[(i0 + 1) % cap] * fr;
        var t = i / n;
        var gain = (g0 + (g1 - g0) * t) * (dk0 + (dk1 - dk0) * t);
        s *= gain;
        outL[i] += s * (l0 + (l1 - l0) * t);
        outR[i] += s * (r0 + (r1 - r0) * t);
        pos += step;
      }
      v.r = pos;
      v.curG = g1; v.curL = l1; v.curR = r1;
    }
    for (i = 0; i < n; i++) { // a hard ceiling: several loud channels must not wrap around
      outL[i] = outL[i] > 1 ? 1 : outL[i] < -1 ? -1 : outL[i];
      outR[i] = outR[i] > 1 ? 1 : outR[i] < -1 ? -1 : outR[i];
    }
  };

  g.ABAudioCore = { Core: Core, parseFrame: parseFrame, decode: decode, panGains: panGains,
    PREBUFFER_S: PREBUFFER_S, MAX_QUEUE_S: MAX_QUEUE_S };

  if (typeof g.registerProcessor === "function" && typeof g.AudioWorkletProcessor === "function") {
    var Processor = class extends g.AudioWorkletProcessor {
      constructor() {
        super();
        this.core = new Core(g.sampleRate);
        var core = this.core;
        this.port.onmessage = function (e) { core.handle(e.data); };
      }
      process(inputs, outputs) {
        var out = outputs[0];
        if (!out || !out[0]) return true;
        this.core.process(out[0], out[1] || out[0]);
        return true;
      }
    };
    g.registerProcessor("ab-mixer", Processor);
  }
})(typeof globalThis !== "undefined" ? globalThis : self);

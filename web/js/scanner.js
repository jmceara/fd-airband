/* Airband UI: the phone layout: below about 560 px the Listen tab shows a "Scanner" above the channels: who is talking now
 * and the previous / pause / next buttons. Under it come the channels in the layout chosen in Settings > Listen page:
 * the cards (layout A, the default: the same cards as a wide screen, one column) or a compact list (layout B) whose rows
 * open a bottom sheet with the controls (listen, solo, volume, details, edit, delete). The same page, no other URL: CSS
 * (@media max-width 560px and the section's ph-list class) swaps them, this component only keeps the view state.
 *
 *   AB.scanner.step(ids, current, dir)   the channel the previous / next button moves to (wraps around)
 *   AB.scanner.now(cards)                the card shown as "Talking now" (the first channel with its squelch open, else null)
 *   AB.scanner.startIds(cards)           what the play button starts: every enabled channel
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;

  // step: the id after (dir = 1) or before (dir = -1) current in ids; with no current one, the first (or the last).
  function step(ids, current, dir) {
    if (!ids.length) return null;
    var i = ids.indexOf(current);
    if (i < 0) return dir < 0 ? ids[ids.length - 1] : ids[0];
    return ids[(i + dir + ids.length) % ids.length];
  }
  function now(cards) {
    for (var i = 0; i < cards.length; i++) if (cards[i].open) return cards[i];
    return null;
  }

  // startIds: what the play button starts: every enabled channel (all of them when none is enabled). The limit of
  // channels heard at once is the mixer's business.
  function startIds(cards) {
    var on = cards.filter(function (c) { return c.enabled !== false; });
    return (on.length ? on : cards).map(function (c) { return c.id; });
  }

  AB.scanner = { step: step, now: now, startIds: startIds };

  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abScanner", function () {
      return {
        items: [], tick: 0, sheet: "",
        init: function () {
          var self = this;
          AB.channels.onChange(function () { self.sync(); });
          AB.mixer.onChange(function () { self.sync(); });
          this.sync();
        },
        sync: function () {
          var next = AB.channels.cards();
          next.forEach(function (c) { c.listening = AB.mixer.listening(c.id); c.solo = AB.mixer.solo(c.id); c.vol = AB.mixer.volume ? AB.mixer.volume(c.id) : 100; });
          var same = next.length === this.items.length;
          for (var i = 0; same && i < next.length; i++) {
            var a = next[i], b = this.items[i];
            if (a.id !== b.id) same = false;
            else {
              b.open = a.open; b.listening = a.listening; b.solo = a.solo; b.meter = a.meter; b.freq = a.freq; b.name = a.name;
              b.last = a.last; b.status = a.status; b.prio = a.prio; b.emg = a.emg; b.vol = a.vol; b.sqText = a.sqText; b.noise = a.noise; b.unit = a.unit;
            }
          }
          if (!same) this.items = next;
          this.tick++;
        },
        get ids() { return this.items.map(function (c) { return c.id; }); },
        get talking() { void this.tick; return AB.scanner.now(this.items); },
        get countText() { void this.$store.app.i18n; return AB.t(this.items.length === 1 ? "scan.count_one" : "scan.count", { n: this.items.length }); },
        get nowLabel() { void this.$store.app.i18n; return AB.t(this.talking ? "scan.talking" : "scan.nobody"); },
        // with nobody talking the card shows the channel being listened to (the first of them), so the screen is never blank
        get shown() {
          void this.tick;
          return this.talking || this.items.filter(function (c) { return c.listening; })[0] || null;
        },
        get nowFreq() { return this.shown ? this.shown.freq : "—"; },
        get nowName() { return this.shown ? this.shown.name : ""; },
        get nowMeter() { return this.talking ? this.talking.meter : 4; },
        get anyListening() { void this.tick; return this.items.some(function (c) { return c.listening; }); },
        tap: function (c) { AB.mixer.toggle(c.id); },
        // the bottom sheet of the compact list (layout B): one channel's controls
        get sheetCh() { void this.tick; var id = this.sheet; return this.items.filter(function (c) { return c.id === id; })[0] || null; },
        openSheet: function (c) { this.sheet = c.id; },
        closeSheet: function () { this.sheet = ""; },
        setVol: function (c, v) { AB.mixer.setVolume(c.id, v); },
        toggleSolo: function (c) { AB.mixer.setSolo(c.id, !AB.mixer.solo(c.id)); },
        // previous / next: the listening moves to the neighbouring channel (one at a time, like a scanner's keys)
        move: function (dir) {
          var cur = AB.mixer.ids()[0] || null, to = AB.scanner.step(this.ids, cur, dir);
          if (!to) return;
          AB.mixer.stopAll();
          AB.mixer.setListening(to, true);
        },
        // pause stops all the browser audio; play starts every channel (one channel alone: tap its row or card)
        pause: function () {
          if (this.anyListening) AB.mixer.stopAll();
          else AB.mixer.setMany(AB.scanner.startIds(this.items));
        },
        // why the sound cannot play (unsupported browser, audio blocked), else nothing
        get problem() { void this.tick; void this.$store.app.i18n; return AB.mixer.problemText(); },
        // listening but nobody is talking yet: say that the silence is normal
        get waiting() { void this.tick; return this.anyListening && !this.talking && !AB.mixer.problem(); }
      };
    });
  });
})(window);

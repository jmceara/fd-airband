/* Airband UI: the phone layout, the design's "Celular" screen: below about 560 px the Listen tab shows a "Scanner" instead of
 * the spectrum and the cards: who is talking now, one big button per channel (a tap listens to it in the browser), and the
 * previous / pause / next buttons. Each channel tile has its own Solo button. The same page, no other URL: CSS (@media max-width 560px) swaps the two, this component only
 * keeps the view state.
 *
 *   AB.scanner.step(ids, current, dir)   the channel the previous / next button moves to (wraps around)
 *   AB.scanner.now(cards)                the card shown as "Talking now" (the first channel with its squelch open, else null)
 *   AB.scanner.startIds(cards, resume)   what the play button starts: the channels it paused, else the one talking, else the first
 *                                        enabled channel (the button must never do nothing)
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

  function startIds(cards, resume) {
    var live = (resume || []).filter(function (id) { return cards.some(function (c) { return c.id === id; }); });
    if (live.length) return live;
    var talk = now(cards);
    if (talk) return [talk.id];
    for (var i = 0; i < cards.length; i++) if (cards[i].enabled !== false) return [cards[i].id];
    return cards.length ? [cards[0].id] : [];
  }

  AB.scanner = { step: step, now: now, startIds: startIds };

  d.addEventListener("alpine:init", function () {
    g.Alpine.data("abScanner", function () {
      return {
        items: [], tick: 0, resume: [],
        init: function () {
          var self = this;
          AB.channels.onChange(function () { self.sync(); });
          AB.mixer.onChange(function () { self.sync(); });
          this.sync();
        },
        sync: function () {
          var next = AB.channels.cards();
          next.forEach(function (c) { c.listening = AB.mixer.listening(c.id); c.solo = AB.mixer.solo(c.id); });
          var same = next.length === this.items.length;
          for (var i = 0; same && i < next.length; i++) {
            var a = next[i], b = this.items[i];
            if (a.id !== b.id) same = false;
            else { b.open = a.open; b.listening = a.listening; b.solo = a.solo; b.meter = a.meter; b.freq = a.freq; b.name = a.name; }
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
        toggleSolo: function (c) { AB.mixer.setSolo(c.id, !AB.mixer.solo(c.id)); },
        // previous / next: the listening moves to the neighbouring channel (one at a time, like a scanner's keys)
        move: function (dir) {
          var cur = AB.mixer.ids()[0] || null, to = AB.scanner.step(this.ids, cur, dir);
          if (!to) return;
          AB.mixer.stopAll();
          AB.mixer.setListening(to, true);
        },
        // pause stops the browser audio and remembers what was heard; the button then resumes it
        pause: function () {
          if (this.anyListening) { this.resume = AB.mixer.ids(); AB.mixer.stopAll(); }
          else { AB.scanner.startIds(this.items, this.resume).forEach(function (id) { AB.mixer.setListening(id, true); }); this.resume = []; }
        },
        // why the sound cannot play (unsupported browser, audio blocked), else nothing
        get problem() { void this.tick; void this.$store.app.i18n; return AB.mixer.problemText(); },
        // listening but nobody is talking yet: say that the silence is normal
        get waiting() { void this.tick; return this.anyListening && !this.talking && !AB.mixer.problem(); }
      };
    });
  });
})(window);

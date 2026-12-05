/* Airband UI: what this page gives the plot kit (spectrum and waterfall, github.com/jmceara/fd-sdr/plotkit).
 *
 *   AB.plotHost.active()            the Listen tab is shown to a signed-in user
 *   AB.plotHost.loadMarkers()       the channels, drawn as bands over the plots
 *   AB.plotHost.saveWidth(ch, hz)   the filter width dragged on a band (the whole channel goes back: PUT replaces it)
 *   AB.plotHost.menu(info)          the right-click menu: edit the channel there, calibrate on the carrier, add a channel
 */
(function (g) {
  "use strict";
  var AB = (g.AB = g.AB || {});
  var d = g.document;
  var RASTER_HZ = 25000;

  // openChannelForm opens the Channels tab with the frequency filled in.
  function openChannelForm(hz, dev, channel) {
    AB.channelDraft = { hz: hz, dev: dev, channel: channel };
    AB.app.show("channels");
  }

  function menu(info) {
    var raster = Math.round(info.hz / RASTER_HZ) * RASTER_HZ, items = [];
    if (info.marker) items.push({ text: AB.t("spec.menu_edit", { name: info.marker.name }), run: function () { openChannelForm(raster, info.dev, info.marker.id); } });
    // calibration: the carrier under the pointer is measured; its known frequency starts as the channel there or the 25 kHz raster
    items.push({ text: AB.t("spec.menu_calibrate"), run: function () {
      d.dispatchEvent(new g.CustomEvent("ab:calibrate", { detail: { dev: info.dev, hz: info.hz, nominal: info.marker ? info.marker.hz : raster } }));
    } });
    items.push({ text: AB.t("spec.menu_add", { mhz: AB.spectrum.fmtMHz(raster) }), run: function () { openChannelForm(raster, info.dev, null); } });
    return items;
  }

  AB.plotHost = {
    active: function () { return !!(AB.app && AB.app.signedIn() && AB.app.tab() === "listen"); },
    loadMarkers: function () { return AB.api.get("channels").then(function (r) { return (r && r.items) || []; }); },
    saveWidth: function (channel, widthHz) {
      var body = JSON.parse(JSON.stringify(channel));
      delete body.live;
      body.advanced = body.advanced || {};
      body.advanced.bandwidth_hz = widthHz;
      return AB.api.put("channels/" + encodeURIComponent(channel.id), body);
    },
    menu: menu
  };
})(window);

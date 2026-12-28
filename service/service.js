'use strict';
// Passes the TV app's requests to the controller. Glasshouse, which runs as
// root, starts the controller itself instead.
var Service = require('webos-service');
var execFile = require('child_process').execFile;
var path = require('path');

var APP = /^io\.github\.nougat00\.glasstunnel(?:-[0-9]+)?$/;
var service = new Service('io.github.nougat00.glasstunnel.service');
// It goes on as the 64-bit one by itself where the TV can run that.
var binary = path.join(__dirname, 'runtime', require('os').arch() === 'arm64' ? 'arm64' : '', 'glasstunnel');

function refuse(message, why) { message.respond({ returnValue: false, errorText: why }); }

['status', 'connect', 'disconnect', 'upload', 'close-upload', 'delete', 'networks'].forEach(function (action) {
  service.register(action, function (message) {
    var id = message.payload.id || '', networks = message.payload.networks || '';
    if (!APP.test(message.sender || '')) return refuse(message, 'Only the GlassTunnel app may use this service.');
    if (typeof id !== 'string' || !/^[A-Za-z0-9_-]{0,80}$/.test(id)) return refuse(message, 'Invalid profile ID.');
    if (typeof networks !== 'string' || networks.length > 1000) return refuse(message, 'Invalid networks.');
    execFile(binary, [action, id, networks], { timeout: 40000 }, function (err, out) {
      var result;
      try {
        if (err) throw err;
        result = JSON.parse(out);
      } catch (e) { return refuse(message, 'Could not run the GlassTunnel controller.'); }
      result.returnValue = true;
      message.respond(result);
      // Started before it was given root: the next request starts it anew, with it.
      if (process.getuid() !== 0) setTimeout(function () { process.exit(0); }, 200);
    });
  });
});

'use strict';
// GlassTunnel's Luna service: passes requests on to the controller, which is a
// program of its own (backend/) and holds the tunnels and the keys.
//
// The app may ask for anything. Other programs that run as root, such as
// Glasshouse, get what SHARED has: which profiles there are, never what is in
// them, and which app uses which. Other apps get nothing.
var Service = require('webos-service');
var execFile = require('child_process').execFile;
var net = require('net');
var path = require('path');

var NAME = 'io.github.nougat00.glasstunnel.service';
var SOCKET = '/var/run/glasstunnel/control';
var APP = /^io\.github\.nougat00\.glasstunnel(?:-[0-9]+)?$/;
// An app always has its ID as the sender; luna-send and Glasshouse's own server have these.
var PROGRAM = /^(?:|com\.webos\.lunasend(?:-[0-9]+)?|com\.palm\.lunasend(?:-[0-9]+)?)$/;
var SHARED = ['status', 'assign', 'prepare', 'upload'];
// What a request may carry, each a string of at most so many characters.
var FIELDS = { id: 80, app: 200, networks: 1000, lang: 100 };

var service = new Service(NAME);
// It goes on as the 64-bit one by itself where the TV can run that.
var binary = path.join(__dirname, 'runtime', 'glasstunnel');
var awake = null;

function refuse(message, why) { message.respond({ returnValue: false, errorCode: 1, errorText: why }); }

function mayAsk(action, sender) {
  return APP.test(sender) || (SHARED.indexOf(action) >= 0 && PROGRAM.test(sender));
}

// What is asked, for the controller; null for what is no request.
function read(action, payload) {
  var q = { do: action };
  for (var k in FIELDS) {
    var v = payload[k] === undefined ? '' : payload[k];
    if (typeof v !== 'string' || v.length > FIELDS[k]) return null;
    if (v) q[k === 'networks' ? 'value' : k] = v;
  }
  if (payload.wait !== undefined) {
    if (typeof payload.wait !== 'number' || !(payload.wait >= 0 && payload.wait <= 10000)) return null;
    q.wait = Math.round(payload.wait);
  }
  return q;
}

// One request over the controller's socket: cb(reply), or cb(null) where none answers.
function send(q, cb) {
  var text = '', over = false, socket = net.connect(SOCKET);
  function end(reply) {
    if (over) return;
    over = true;
    clearTimeout(limit);
    socket.destroy();
    cb(reply);
  }
  var limit = setTimeout(function () { end(null); }, 40000);
  socket.setEncoding('utf8');
  socket.on('connect', function () { socket.write(JSON.stringify(q) + '\n'); });
  socket.on('data', function (d) {
    text += d;
    if (text.charAt(text.length - 1) !== '\n') return;
    var reply = null;
    try { reply = JSON.parse(text); } catch (e) {}
    end(reply);
  });
  socket.on('error', function () { end(null); });
  socket.on('close', function () { end(null); });
}

// send, with the controller started first where it is not running.
function ask(q, cb) {
  send(q, function (reply) {
    if (reply) return cb(reply);
    execFile(binary, ['status', q.lang || ''], { timeout: 40000 }, function (err, out) {
      var first = null;
      try { first = JSON.parse(out); } catch (e) {}
      if (err || !first) return cb(null);
      // Without root, say; the controller's own words for it.
      if (!first.profiles) return cb(first);
      send(q, cb);
    });
  });
}

// Kept from closing while apps have VPNs, so that one being opened does not wait
// for the service to start.
function stay(apps) {
  var wanted = Object.keys(apps || {}).length > 0;
  if (wanted && !awake) service.activityManager.create('glasstunnel', function (activity) { awake = activity; });
  if (!wanted && awake) {
    service.activityManager.complete(awake, function () {});
    awake = null;
  }
}

['status', 'assign', 'prepare', 'upload', 'connect', 'disconnect', 'close-upload', 'delete', 'networks'].forEach(function (action) {
  service.register(action, function (message) {
    if (!mayAsk(action, String(message.sender || ''))) return refuse(message, 'Only GlassTunnel and programs with root may ask this.');
    var q = read(action, message.payload || {});
    if (!q) return refuse(message, 'Invalid request.');
    ask(q, function (reply) {
      if (!reply) return refuse(message, 'Could not run the GlassTunnel controller.');
      stay(reply.apps);
      reply.returnValue = true;
      message.respond(reply);
      // Started before it was given root: the next request starts it anew, with it.
      if (process.getuid() !== 0) setTimeout(function () { process.exit(0); }, 200);
    });
  });
});

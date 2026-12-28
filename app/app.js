// Plain ES5: the oldest TVs run this in Chromium 38.
(function () {
  'use strict';
  var NAME = 'io.github.nougat00.glasstunnel.service';
  var SERVICE = 'luna://' + NAME + '/';
  // Homebrew Channel's own way to let an app's service run as root.
  var HOMEBREW = 'luna://org.webosbrew.hbchannel.service/exec';
  var ELEVATE = '/media/developer/apps/usr/palm/services/org.webosbrew.hbchannel.service/elevate-service ' + NAME;
  var NO_ROOT = 'Turn on root access in Homebrew Channel, then open GlassTunnel again.';
  // The keys that reach the app; 461 is the remote's Back.
  var BACK = [461, 27], OK = 13, LEFT = 37, UP = 38, RIGHT = 39, DOWN = 40;
  var profiles = [], selected = '', active = '', answered = false, modal = '', busy = false;
  var bridges = [], uploadKey = '', returnFocus = null, poll = null, epoch = 0, refreshing = false;
  var words = {};

  function el(id) { return document.getElementById(id); }
  function t(text, arg) { return (words[text] || text).replace('{0}', function () { return arg || ''; }); }
  function pickLanguage() {
    var all = window.GLASSTUNNEL_I18N || {}, tag = String(navigator.language || 'en').toLowerCase(), base = tag.split('-')[0];
    var lang = all[tag] ? tag : all[base] ? base : 'en';
    words = all[lang] || {};
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === 'ar' ? 'rtl' : 'ltr';
    Array.prototype.forEach.call(document.querySelectorAll('[data-t]'), function (n) { n.textContent = t(n.getAttribute('data-t')); });
  }

  // A fresh install has no root yet: it is asked for once, and the request made again.
  var elevated = false;
  function request(action, payload, done) {
    call(SERVICE + action, payload, function (err, data) {
      if (elevated || !data || data.key !== NO_ROOT) { done(err, data); return; }
      elevated = true;
      call(HOMEBREW, { command: ELEVATE }, function () {
        // The service without root closes by itself meanwhile.
        setTimeout(function () { call(SERVICE + action, payload, done); }, 1000);
      });
    });
  }
  function call(url, payload, done) {
    var silent = t('GlassTunnel did not answer. Try again, or restart the TV.');
    if (!window.PalmServiceBridge) { done(silent); return; }
    var bridge = new window.PalmServiceBridge(), finished = false;
    bridges.push(bridge);
    var timeout = setTimeout(function () { finish(silent); }, 45000);
    function finish(error, data) {
      if (finished) return;
      finished = true;
      bridges.splice(bridges.indexOf(bridge), 1);
      clearTimeout(timeout);
      done(error, data);
    }
    bridge.onservicecallback = function (raw) {
      var reply;
      try { reply = JSON.parse(raw); } catch (e) { finish(silent); return; }
      if (reply.returnValue === false || reply.errorText) finish(silent);
      else finish(reply.key ? t(reply.key, reply.arg) : reply.error, reply);
    };
    try { bridge.call(url, JSON.stringify(payload)); } catch (e) { finish(silent); }
  }

  function buttons() {
    return Array.prototype.filter.call(document.querySelectorAll(modal ? '#shade input,#shade button' : 'main button'),
      function (b) { return !b.hidden; });
  }
  function focus(b) {
    var all = buttons();
    if (b && all.indexOf(b) >= 0) b.focus(); else if (all.length) all[0].focus();
  }
  function current() { return profiles.filter(function (p) { return p.id === selected; })[0]; }

  function paint() {
    var had = document.activeElement, hadId = had && had.id, hadProfile = had && had.getAttribute('data-id');
    el('profiles').textContent = '';
    profiles.forEach(function (p) {
      var b = document.createElement('button'), only = document.createElement('small');
      b.className = 'profile';
      b.setAttribute('data-id', p.id);
      b.setAttribute('aria-pressed', String(p.id === selected));
      b.textContent = p.name;
      var notes = [];
      if (p.networks && p.networks.length) notes.push(t('Only {0}', p.networks.join(', ')));
      // One that Glasshouse has connected for an app; the one connected here is in the status line.
      if (p.used && p.id !== active) notes.push(p.state === 'connected' ? t('Connected') : t('Waiting for the VPN server…'));
      if (notes.length) { only.textContent = notes.join(' · '); b.appendChild(only); }
      b.onclick = function () { selected = p.id; paint(); focus(el('connect')); };
      el('profiles').appendChild(b);
    });
    el('empty').hidden = !!profiles.length;
    el('connect').hidden = !profiles.length && !active;
    el('delete').hidden = el('networks').hidden = !current();
    el('connect').textContent = active ? t('Disconnect') : t('Connect');
    var on = profiles.filter(function (p) { return p.id === active; })[0];
    el('status').className = active && answered ? 'up' : '';
    el('status').textContent = !active ? t('Disconnected')
      : (answered ? t('Connected') : t('Waiting for the VPN server…')) + (on ? ' · ' + on.name : '');
    if (!modal) focus(hadProfile ? document.querySelector('[data-id="' + hadProfile + '"]') : el(hadId || 'connect'));
  }
  function refresh(done) {
    if (refreshing) { if (done) done(false); return; }
    refreshing = true;
    request('status', {}, function (err, data) {
      refreshing = false;
      if (err) { el('notice').textContent = err; el('status').textContent = ''; focus(document.activeElement); if (done) done(false); return; }
      profiles = data.profiles || [];
      active = data.active || '';
      answered = !!data.answered;
      if (!current()) selected = active || (profiles.length ? profiles[0].id : '');
      paint();
      if (done) done(true, data);
    });
  }

  function close() {
    var old = modal;
    modal = '';
    epoch++;
    clearInterval(poll);
    el('shade').hidden = true;
    if (old === 'upload' && uploadKey) request('close-upload', { id: uploadKey }, function () {});
    uploadKey = '';
    focus(returnFocus);
  }
  function open(kind, title, detail, confirm) {
    returnFocus = document.activeElement;
    modal = kind;
    epoch++;
    el('shade').hidden = false;
    el('title').textContent = title;
    el('detail').textContent = detail;
    el('url').textContent = el('problem').textContent = '';
    el('list').hidden = kind !== 'networks';
    el('confirm').hidden = !confirm;
    el('confirm').textContent = confirm || '';
    el('cancel').textContent = confirm ? t('Cancel') : t('Close');
    el('cancel').focus();
  }
  // Runs one change at a time; the reply's error goes to say, none when it worked.
  function change(action, payload, say) {
    if (busy) return;
    busy = true;
    say(t('Working…'));
    request(action, payload, function (err) {
      busy = false;
      say(err || '', !err);
      refresh();
    });
  }
  function notice(text) { el('notice').textContent = text; }

  el('connect').onclick = function () { change(active ? 'disconnect' : 'connect', { id: active ? '' : selected }, notice); };
  el('delete').onclick = function () {
    var p = current();
    if (p && !busy) open('delete', t('Delete {0}?', p.name), '', t('Delete'));
  };
  el('networks').onclick = function () {
    var p = current();
    if (!p || busy) return;
    open('networks', t('Only these networks'), t('Only traffic to these addresses uses the VPN, such as 192.168.50.0/24 for a home network or 192.168.50.10 for one server. Leave it empty to follow the profile.'), t('Save'));
    el('list').value = (p.networks || []).join(', ');
    el('list').focus();
  };
  el('confirm').onclick = function () {
    if (modal === 'delete') { close(); change('delete', { id: selected }, notice); return; }
    change('networks', { id: selected, networks: el('list').value }, function (text, ok) {
      el('problem').textContent = text;
      if (ok) close();
    });
  };
  el('cancel').onclick = close;
  el('retry').onclick = function () { if (!busy) { notice(''); refresh(); } };
  el('add').onclick = function () {
    if (busy) return;
    open('upload', t('Add a VPN profile'), t('Working…'));
    var mine = epoch;
    request('upload', {}, function (err, data) {
      if (mine !== epoch) { if (data && data.session) request('close-upload', { id: data.session }, function () {}); return; }
      if (err) { el('detail').textContent = err; return; }
      uploadKey = data.session;
      el('url').textContent = data.url;
      el('detail').textContent = t('Open this address on a computer or phone on the same network and choose your .conf files. It works once, for 10 minutes.');
      var deadline = Date.now() + 600000;
      poll = setInterval(function () {
        if (Date.now() > deadline) {
          clearInterval(poll);
          el('url').textContent = '';
          el('detail').textContent = t('The address expired. Choose Add profile again.');
          return;
        }
        refresh(function (ok, status) { if (mine === epoch && ok && status.uploaded === data.session) close(); });
      }, 1800);
    });
  };

  function move(k) {
    var b = buttons(), at = b.indexOf(document.activeElement), rows = modal ? 0 : el('profiles').children.length;
    if (!b.length) return;
    var rtl = document.documentElement.dir === 'rtl', back = k === UP || k === (rtl ? RIGHT : LEFT);
    var next = at + (back ? -1 : 1);
    if (rows && at >= 0 && at < rows && k === (rtl ? LEFT : RIGHT)) next = rows;
    if (rows && at >= rows && k === UP) next = Math.max(0, profiles.map(function (p) { return p.id; }).indexOf(selected));
    b[Math.min(b.length - 1, Math.max(0, next))].focus();
  }
  document.addEventListener('keydown', function (e) {
    var k = e.keyCode, typing = document.activeElement === el('list');
    if (BACK.indexOf(k) >= 0) {
      e.preventDefault();
      if (modal) close(); else if (window.PalmSystem && window.PalmSystem.platformBack) window.PalmSystem.platformBack();
    } else if (k === OK) {
      e.preventDefault();
      if (typing) el('confirm').focus();
      else if (!e.repeat && buttons().indexOf(document.activeElement) >= 0) document.activeElement.click();
    } else if (k >= LEFT && k <= DOWN && !(typing && (k === LEFT || k === RIGHT))) {
      e.preventDefault();
      move(k);
    }
  });
  // "Waiting for the VPN server" turns into "Connected" by itself.
  setInterval(function () { if (active && !answered && !busy && !modal) refresh(); }, 3000);

  pickLanguage();
  refresh();
}());

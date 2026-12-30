// Plain ES5: the oldest TVs run this in Chromium 38.
(function () {
  'use strict';
  var NAME = 'io.github.nougat00.glasstunnel.service';
  var SERVICE = 'luna://' + NAME + '/';
  // Homebrew Channel's own way to let an app's service run as root.
  var HOMEBREW = 'luna://org.webosbrew.hbchannel.service/exec';
  var ELEVATE = '/media/developer/apps/usr/palm/services/org.webosbrew.hbchannel.service/elevate-service ' + NAME;
  var NO_ROOT = 'Turn on root access in Homebrew Channel, then open GlassTunnel VPN again.';
  var LIMITING = 'Enter your server\'s address, such as 192.168.50.10, or its whole network, such as 192.168.50.0/24. Only connections to it then use this VPN, in every app, and several such VPNs work at once. The rest of the TV\'s traffic does not change. If left empty, the VPN takes all the traffic its file allows.';
  // The keys that reach the app; 461 is the remote's Back.
  var BACK = [461, 27], OK = 13, LEFT = 37, UP = 38, RIGHT = 39, DOWN = 40;
  var profiles = [], active = '', answered = false, loaded = false, busy = false, refreshing = false;
  // What is on screen: the list of profiles, one of them (chosen), or its networks.
  var view = 'list', chosen = '', rows = [], confirming = '', confirmTimer = null;
  // The page that takes files, while there is one.
  var NO_PAGE = { key: '', url: '', until: 0 }, upload = NO_PAGE;
  var bridges = [], words = {};

  function el(id) { return document.getElementById(id); }
  function t(text, arg) { return (words[text] || text).replace('{0}', function () { return arg || ''; }); }
  function pickLanguage() {
    var all = window.GLASSTUNNEL_I18N || {}, tag = String(navigator.language || 'en').toLowerCase(), base = tag.split('-')[0];
    var lang = all[tag] ? tag : all[base] ? base : 'en';
    words = all[lang] || {};
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === 'ar' ? 'rtl' : 'ltr';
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
    var silent = t('GlassTunnel VPN did not answer. Try again, or restart the TV.');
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

  function notice(text) { el('notice').textContent = text || ''; }
  function find(id) { return profiles.filter(function (p) { return p.id === id; })[0]; }

  // A profile's state in a word or two, and its colour.
  function state(p) {
    if (p.problem) return [t('Disconnected'), 'bad'];
    if (p.state === 'waiting') return [t('Waiting for the VPN server'), 'warn'];
    if (p.state === 'connected') return [t('Connected'), 'on'];
    return [p.state === 'ready' ? t('Ready') : t('Off'), 'off'];
  }
  function reach(p) {
    return p.networks && p.networks.length ? t('Only {0}', p.networks.join(', ')) : p.wide ? t('All traffic') : t('Only the networks in the file');
  }

  // The same in a sentence, with what it means beside other profiles.
  function about(p) { return reach(p) + '.' + (p.wide ? ' ' + t('Takes all traffic, so only one such VPN is used at a time.') : p.always ? ' ' + t('On for every app, together with your other VPNs.') : ''); }

  // The rows of each view. One has a key of its own, by which the selection stays on it.
  function list() {
    var r = [{ head: t('VPN profiles') }];
    profiles.forEach(function (p) {
      var s = state(p);
      r.push({ key: 'p:' + p.id, label: p.name, value: s[0], cls: s[1], hint: about(p), warn: p.problem, press: t('Press OK to open'),
        act: function () { show('profile', p.id); } });
    });
    r.push({ key: 'add', label: t('Add .conf files'), url: upload.url, press: upload.url ? t('Close') : t('Press OK to open'), act: toggleUpload,
      hint: (profiles.length ? '' : t('Add a WireGuard or AmneziaWG configuration file to get started.') + ' ') +
        t('Shows an address to open on a phone or computer on the same network, where you choose the files. It works once, for 10 minutes.') });
    return r;
  }
  function back(to, label) { return { key: 'back', label: '‹ ' + label, press: t('Press OK or Back to return'), act: function () { show(to, chosen); } }; }
  function profile() {
    var p = find(chosen), on = p.always || p.id === active, s = state(p);
    return [back('list', t('VPN profiles')), { head: p.name },
      { key: 'connect', label: on ? t('Disconnect') : t('Connect'), value: s[0], cls: s[1], hint: about(p), warn: p.problem, press: on ? t('Disconnect') : t('Connect'),
        act: function () { change(on ? 'disconnect' : 'connect', { id: p.id }); } },
      { key: 'networks', label: t('Only these addresses'), value: (p.networks || []).join(', '), press: t('Press OK to change'),
        hint: t(LIMITING),
        act: function () { show('networks', p.id); } },
      { key: 'delete', label: t('Delete'), value: confirming ? t('Confirm?') : '', cls: 'warn', press: confirming ? t('Confirm?') : t('Delete'),
        act: function () {
          if (!confirming) return confirm(p.id);
          confirm('');
          change('delete', { id: p.id });
        } }];
  }
  function networks() {
    var p = find(chosen);
    return [back('profile', p.name), { head: t('Only these addresses') },
      { key: 'typed', input: (p.networks || []).join(', '), label: t('Only these addresses'),
        hint: t(LIMITING) },
      { key: 'save', label: t('Save'), press: t('Save'), act: function () {
        change('networks', { id: p.id, networks: el('typed').value }, function () { show('profile', p.id); });
      } }];
  }

  // Deleting takes a second press within five seconds.
  function confirm(id) {
    clearTimeout(confirmTimer);
    confirming = id;
    if (id) confirmTimer = setTimeout(function () { confirming = ''; paint(); }, 5000);
    paint();
  }

  function show(what, id) {
    var from = view === 'networks' ? 'networks' : view === 'profile' ? 'p:' + chosen : '';
    clearTimeout(confirmTimer);
    confirming = '';
    view = what;
    chosen = id || '';
    notice();
    draw(what === 'networks' ? 'typed' : from);
  }

  function build() {
    if (view !== 'list' && !find(chosen)) view = 'list';
    return view === 'list' ? list() : view === 'profile' ? profile() : networks();
  }
  function header() {
    var on = profiles.filter(function (p) { return p.used || p.id === active; });
    var up = on.every(function (p) { return p.id === active ? answered : p.state === 'connected'; });
    el('status').textContent = !loaded ? '' : !on.length ? t('Disconnected') :
      (up ? t('Connected') : t('Waiting for the VPN server')) + ' · ' + on.map(function (p) { return p.name; }).join(', ');
  }
  function draw(at) {
    rows = build();
    header();
    var box = el('rows');
    box.textContent = '';
    rows.forEach(function (r) {
      var n = document.createElement(r.head ? 'div' : r.input !== undefined ? 'input' : 'button');
      if (r.head) { n.className = 'head'; n.textContent = r.head; }
      else if (r.input !== undefined) {
        n.type = 'text';
        n.dir = 'ltr';
        n.autocomplete = 'off';
        n.value = r.input;
        n.setAttribute('aria-label', r.label);
      } else {
        var label = document.createElement('span'), value = document.createElement('span');
        n.className = 'row';
        label.className = 'label';
        label.textContent = r.label;
        value.className = 'value ' + (r.cls || '');
        value.textContent = r.value || '';
        n.appendChild(label);
        n.appendChild(value);
        n.onclick = function () { if (!busy) r.act(); };
      }
      if (r.key) { n.id = r.key; n.onfocus = function () { hint(r); }; }
      box.appendChild(n);
    });
    var all = stops(), first = all[view === 'list' ? 0 : 1];
    (at && el(at) || first).focus();
  }
  function stops() { return Array.prototype.slice.call(document.querySelectorAll('#rows button,#rows input')); }
  // Drawn again with the selection where it was; never under what is being typed.
  function paint() {
    var on = document.activeElement;
    header();
    if (view !== 'networks' && JSON.stringify(build()) !== JSON.stringify(rows)) draw(on && on.id);
  }

  function hint(r) {
    el('hint-title').textContent = r.label;
    el('hint-body').textContent = r.hint || '';
    el('hint-warn').textContent = r.warn || '';
    el('hint-act').textContent = r.press || '';
    el('hint-qr').hidden = !r.url;
    if (!r.url) return;
    el('url').textContent = r.url.replace('http://', '');
    if (window.qrDraw(el('qr'), r.url)) el('qr').removeAttribute('hidden'); else el('qr').setAttribute('hidden', '');
  }

  function refresh() {
    if (refreshing) return;
    refreshing = true;
    request('status', {}, function (err, data) {
      refreshing = false;
      if (err) { notice(err); if (!loaded) draw(); return; }
      var first = !loaded;
      if (first) notice();
      loaded = true;
      profiles = data.profiles || [];
      active = data.active || '';
      answered = !!data.answered;
      if (upload.key && data.uploaded === upload.key) { upload = NO_PAGE; notice(t('Added')); }
      if (upload.key && Date.now() > upload.until) { upload = NO_PAGE; notice(t('The address expired.')); }
      if (first) draw(); else paint();
    });
  }

  // One change at a time; done is called when it worked.
  function change(action, payload, done) {
    busy = true;
    notice(t('Working…'));
    request(action, payload, function (err) {
      busy = false;
      notice(err);
      if (!err && done) done();
      refresh();
    });
  }

  function toggleUpload() {
    if (upload.key) {
      request('close-upload', { id: upload.key }, function () {});
      upload = NO_PAGE;
      return paint();
    }
    busy = true;
    notice(t('Working…'));
    request('upload', {}, function (err, data) {
      busy = false;
      notice(err);
      if (err) return;
      upload = { key: data.session, url: data.url, until: Date.now() + 600000 };
      paint();
    });
  }

  function goBack() {
    if (view !== 'list') { show(view === 'networks' ? 'profile' : 'list', chosen); return; }
    if (window.PalmSystem && window.PalmSystem.platformBack) window.PalmSystem.platformBack();
  }
  document.addEventListener('keydown', function (e) {
    var k = e.keyCode, on = document.activeElement, typing = on && on.id === 'typed', all = stops(), at = all.indexOf(on);
    var out = document.documentElement.dir === 'rtl' ? RIGHT : LEFT;
    if (BACK.indexOf(k) >= 0) goBack();
    else if (k === OK) {
      if (typing) el('save').focus(); else if (!e.repeat && at >= 0) on.click();
    } else if (k === UP || k === DOWN) {
      if (all.length) all[Math.min(all.length - 1, Math.max(0, at + (k === UP ? -1 : 1)))].focus();
    } else if (typing || (k !== LEFT && k !== RIGHT)) return;
    else if (k === out && view !== 'list') goBack();
    e.preventDefault();
  });
  // Follows what Glasshouse changes, and "Waiting for the VPN server" turning into "Connected".
  setInterval(function () { if (!busy && !document.hidden) refresh(); }, 3000);

  pickLanguage();
  refresh();
}());

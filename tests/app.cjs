// The TV app with the remote's keys, against a stand-in for its service. Needs jsdom.
const assert = require('node:assert/strict'), fs = require('node:fs'), path = require('node:path');
const { JSDOM } = require('jsdom');
const file = f => fs.readFileSync(path.join(__dirname, '../app', f), 'utf8');
const tick = ms => new Promise(r => setTimeout(r, ms));

(async () => {
  const dom = new JSDOM(file('index.html'), { runScripts: 'outside-only' });
  const w = dom.window, d = w.document, $ = id => d.getElementById(id);
  const tv = { profiles: [{ id: 'a', name: 'First', networks: [] }, { id: 'b', name: '<b>Second', networks: ['10.0.0.0/8'], used: true, state: 'connected' }], active: '', answered: false, uploaded: '' };
  let left = false, fail = null, root = false;
  const sent = [];
  Object.defineProperty(w.navigator, 'language', { value: 'pl-PL' });
  w.PalmSystem = { platformBack() { left = true; } };
  w.PalmServiceBridge = function () {
    this.call = (url, raw) => {
      if (url === 'luna://org.webosbrew.hbchannel.service/exec') {
        assert.match(JSON.parse(raw).command, /\/elevate-service io\.github\.nougat00\.glasstunnel\.service$/);
        root = true;
        return this.onservicecallback('{"returnValue":true}');
      }
      if (!root) return this.onservicecallback(JSON.stringify({ returnValue: true, error: 'x', key: 'Turn on root access in Homebrew Channel, then open GlassTunnel again.' }));
      const action = url.replace('luna://io.github.nougat00.glasstunnel.service/', ''), p = JSON.parse(raw);
      let r = tv;
      if (action !== 'status') { sent.push([action, p.id, p.networks]); r = fail || {}; }
      if (!fail) {
        if (action === 'connect') tv.active = p.id;
        if (action === 'disconnect') tv.active = '';
        if (action === 'delete') tv.profiles = tv.profiles.filter(x => x.id !== p.id);
        if (action === 'networks') tv.profiles.find(x => x.id === p.id).networks = [p.networks];
        if (action === 'upload') r = { url: 'http://192.0.2.1:1000/demo/', session: 'demo' };
      }
      this.onservicecallback(JSON.stringify({ returnValue: true, ...r }));
    };
  };
  w.eval(file('i18n.js'));
  w.eval(file('app.js'));
  const key = k => d.activeElement.dispatchEvent(new w.KeyboardEvent('keydown', { keyCode: k, bubbles: true }));
  const on = id => assert.equal(d.activeElement.id, id);
  const [LEFT, UP, RIGHT, DOWN, OK, BACK] = [37, 38, 39, 40, 13, 461];

  assert.equal(d.documentElement.lang, 'pl');
  for (let i = 0; i < 100 && !d.querySelector('.profile'); i++) await tick(50);
  assert.ok(root, 'a fresh install asks for root');
  on('connect');
  assert.equal($('add').textContent, 'Dodaj profil');
  assert.equal(d.querySelectorAll('#profiles b').length, 0, 'a name is text');
  assert.ok($('profiles').textContent.includes('Tylko 10.0.0.0/8 · Połączono'), 'connected for an app');

  d.querySelector('.profile').focus();
  key(DOWN); key(OK); on('connect'); key(OK);
  assert.equal(tv.active, 'b');
  assert.ok($('status').textContent.startsWith('Oczekiwanie na serwer VPN'));
  tv.answered = true; $('retry').click();
  assert.equal($('status').textContent, 'Połączono · <b>Second');
  $('connect').focus(); key(OK); assert.equal(tv.active, '');

  key(RIGHT); on('networks'); key(OK); on('list');
  assert.equal($('list').value, '10.0.0.0/8');
  key(LEFT); on('list');
  $('list').value = 'x'; fail = { error: 'x is not a network address.', key: '{0} is not a network address.', arg: 'x' };
  key(OK); on('confirm'); key(OK);
  assert.equal($('problem').textContent, 'x nie jest adresem sieci.');
  assert.ok(!$('shade').hidden, 'a refused list stays open');
  fail = null; $('list').value = '192.168.50.0/24'; key(OK);
  assert.ok($('shade').hidden); on('networks');
  assert.deepEqual(sent.at(-1), ['networks', 'b', '192.168.50.0/24']);

  key(RIGHT); on('add'); key(RIGHT); on('delete'); key(OK); on('cancel'); key(OK);
  assert.equal(tv.profiles.length, 2);
  key(OK); key(RIGHT); on('confirm'); key(OK);
  assert.equal(tv.profiles.length, 1);

  $('add').click();
  assert.ok($('url').textContent.includes('demo'));
  tv.uploaded = 'demo'; tv.profiles.push({ id: 'c', name: 'Third', networks: [] });
  for (let i = 0; i < 100 && !$('shade').hidden; i++) await tick(50);
  assert.ok($('shade').hidden, 'closed once the profile is there');
  key(BACK); assert.ok(left);
  console.log('PASS app.cjs');
  w.close();
})().catch(e => { console.error(e); process.exitCode = 1; });

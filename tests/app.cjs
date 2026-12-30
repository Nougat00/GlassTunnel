// The TV app with the remote's keys, against a stand-in for its service. Needs jsdom.
const assert = require('node:assert/strict'), fs = require('node:fs'), path = require('node:path');
const { JSDOM } = require('jsdom');
const file = f => fs.readFileSync(path.join(__dirname, '../app', f), 'utf8');
const tick = ms => new Promise(r => setTimeout(r, ms));

(async () => {
  const dom = new JSDOM(file('index.html'), { runScripts: 'outside-only', pretendToBeVisual: true });
  const w = dom.window, d = w.document, $ = id => d.getElementById(id);
  const tv = { profiles: [{ id: 'a', name: 'First', networks: [], wide: true, state: 'off' }, { id: 'b', name: '<b>Second', networks: ['10.0.0.0/8'], used: true, always: true, state: 'connected' }], active: '', answered: false, uploaded: '' };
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
      if (!root) return this.onservicecallback(JSON.stringify({ returnValue: true, error: 'x', key: 'Turn on root access in Homebrew Channel, then open GlassTunnel VPN again.' }));
      const action = url.replace('luna://io.github.nougat00.glasstunnel.service/', ''), p = JSON.parse(raw);
      let r = tv;
      if (action !== 'status') { sent.push([action, p.id, p.networks]); r = fail || {}; }
      if (!fail) {
        const one = tv.profiles.find(x => x.id === p.id);
        if (action === 'connect') { if (one.wide) tv.active = p.id; else one.always = one.used = true; }
        if (action === 'disconnect') { if (one.wide) tv.active = ''; else one.always = one.used = false; }
        if (action === 'delete') tv.profiles = tv.profiles.filter(x => x.id !== p.id);
        if (action === 'networks') tv.profiles.find(x => x.id === p.id).networks = [p.networks];
        if (action === 'upload') r = { url: 'http://192.0.2.1:1000/demo/', session: 'demo' };
      }
      this.onservicecallback(JSON.stringify({ returnValue: true, ...r }));
    };
  };
  w.eval(file('i18n.js'));
  w.eval(file('qr.js'));
  w.eval(file('app.js'));
  const key = k => d.activeElement.dispatchEvent(new w.KeyboardEvent('keydown', { keyCode: k, bubbles: true }));
  const on = id => assert.equal(d.activeElement.id, id);
  const row = id => $(id).textContent, act = () => $('hint-act').textContent;
  const until = async f => { for (let i = 0; i < 160 && !f(); i++) await tick(50); assert.ok(f(), String(f)); };
  const [LEFT, UP, RIGHT, DOWN, OK, BACK] = [37, 38, 39, 40, 13, 461];

  assert.equal(d.documentElement.lang, 'pl');
  await until(() => $('p:a'));
  assert.ok(root, 'a fresh install asks for root');
  on('p:a');
  assert.equal($('status').textContent, 'Połączono · <b>Second', 'the VPN of the app in front');
  assert.equal(row('add'), 'Dodaj pliki .conf');
  assert.equal(d.querySelectorAll('#rows b').length, 0, 'a name is text');
  assert.equal(row('p:a'), 'FirstWył.');
  assert.equal(row('p:b'), '<b>SecondPołączono', 'connected for an app');
  key(DOWN); on('p:b');
  assert.equal($('hint-body').textContent, 'Tylko 10.0.0.0/8. Włączony dla każdej aplikacji, razem z innymi VPN.');

  // One profile: connect, and back out again.
  key(UP); on('p:a'); key(OK); on('connect'); assert.equal(act(), 'Połącz');
  key(OK); assert.equal(tv.active, 'a'); on('connect'); assert.equal(act(), 'Rozłącz');
  assert.equal($('status').textContent, 'Oczekiwanie na serwer VPN · First, <b>Second', 'one waits, the other is up');
  tv.answered = true;
  await until(() => $('status').textContent === 'Połączono · First, <b>Second');
  key(OK); assert.equal(tv.active, '');
  key(UP); on('back'); key(OK); on('p:a'); key(DOWN);
  // One for some addresses is on by itself, and can be turned off.
  key(OK); on('connect'); assert.equal(act(), 'Rozłącz');
  key(OK); assert.equal(act(), 'Połącz'); assert.deepEqual(sent.at(-1).slice(0, 2), ['disconnect', 'b']);
  key(OK); assert.equal(act(), 'Rozłącz'); assert.ok(tv.profiles[1].always);
  key(UP); key(OK); on('p:b');
  key(OK); on('connect'); key(LEFT); on('p:b'); key(LEFT); on('p:b'); assert.ok(!left);

  tv.profiles[1].used = false; tv.profiles[1].state = 'ready';
  await until(() => $('status').textContent === 'Rozłączono');

  // Its networks.
  key(OK); key(DOWN); on('networks'); key(OK); on('typed');
  assert.equal($('typed').value, '10.0.0.0/8');
  key(LEFT); on('typed');
  $('typed').value = 'x'; fail = { error: 'x is not a network address.', key: '{0} is not a network address.', arg: 'x' };
  key(OK); on('save'); key(OK);
  assert.equal($('notice').textContent, 'x nie jest adresem sieci.');
  assert.equal($('typed').value, 'x', 'a refused list stays as typed');
  fail = null; $('typed').value = '192.168.50.0/24'; key(OK);
  on('networks');
  assert.deepEqual(sent.at(-1), ['networks', 'b', '192.168.50.0/24']);
  assert.equal(row('networks'), 'Tylko te adresy192.168.50.0/24');

  // Deleting takes two presses.
  key(DOWN); on('delete'); key(OK); on('delete');
  assert.equal(tv.profiles.length, 2); assert.equal(row('delete'), 'UsuńPotwierdzić?');
  key(OK);
  assert.equal(tv.profiles.length, 1); on('p:a');

  // Files from a phone: the address comes and goes, and ends once it was used.
  key(DOWN); on('add'); key(OK);
  assert.ok(!$('hint-qr').hidden); assert.equal($('url').textContent, '192.0.2.1:1000/demo/'); assert.ok($('qr').querySelector('path'));
  key(OK); assert.ok($('hint-qr').hidden); assert.deepEqual(sent.at(-1).slice(0, 2), ['close-upload', 'demo']);
  key(OK); tv.uploaded = 'demo'; tv.profiles.push({ id: 'c', name: 'Third', networks: [], state: 'off' });
  await until(() => $('p:c'));
  on('add'); assert.ok($('hint-qr').hidden); assert.equal($('notice').textContent, 'Dodano');
  key(BACK); assert.ok(left);
  console.log('PASS app.cjs');
  w.close();
})().catch(e => { console.error(e); process.exit(1); });

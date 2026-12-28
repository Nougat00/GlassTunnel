// The Luna service, with stand-ins for webOS's module and for the controller.
const assert = require('node:assert/strict'), fs = require('node:fs'), net = require('node:net'), os = require('node:os'), path = require('node:path'), vm = require('node:vm');

(async () => {
  const dir = fs.mkdtempSync('/tmp/gt-'), socket = path.join(dir, 'control');
  const methods = {}, asked = [], activities = [];
  let started = 0, reply = { profiles: [], apps: {} }, server;
  const listen = () => new Promise(done => {
    server = net.createServer(c => c.on('data', d => { asked.push(JSON.parse(d)); c.write(JSON.stringify(reply) + '\n'); c.end(); })).listen(socket, done);
  });
  function Service() {
    this.register = (name, fn) => { methods[name] = fn; };
    this.activityManager = { create: (n, cb) => { activities.push('on'); cb({}); }, complete: () => activities.push('off') };
  }
  const modules = {
    'webos-service': Service, net, path,
    child_process: { execFile: async (file, args, o, cb) => {
      assert.match(file, /runtime\/glasstunnel$/); assert.equal(args[0], 'status');
      started++; await listen(); cb(null, JSON.stringify(reply));
    } }
  };
  const code = fs.readFileSync(path.join(__dirname, '../service/service.js'), 'utf8').replace('/var/run/glasstunnel/control', socket);
  vm.runInNewContext(code, { require: m => modules[m], __dirname: '/s', setTimeout, clearTimeout, process: { getuid: () => 0 } });
  const call = (method, sender, payload) => new Promise(respond => methods[method]({ sender, payload, respond }));

  let r = await call('status', 'com.webos.lunasend-123', { lang: 'pl' });
  assert.equal(r.returnValue, true);
  assert.equal(started, 1, 'the controller is started where it is not running');
  assert.deepEqual(asked.pop(), { do: 'status', lang: 'pl' });
  assert.deepEqual(activities, []);

  reply = { profiles: [], apps: { youtube: 'a' } };
  r = await call('assign', '', { app: 'youtube', id: 'a', networks: '10.0.0.0/8' });
  assert.deepEqual(asked.pop(), { do: 'assign', app: 'youtube', id: 'a', value: '10.0.0.0/8' });
  assert.equal(JSON.stringify(r.apps), '{"youtube":"a"}');
  await call('prepare', 'com.webos.lunasend-9', { app: 'youtube', wait: 1500 });
  assert.deepEqual(asked.pop(), { do: 'prepare', app: 'youtube', wait: 1500 });
  assert.deepEqual(activities, ['on'], 'kept running once, while an app has a VPN');
  reply = { profiles: [], apps: {} };
  await call('assign', '', { app: 'youtube' });
  assert.deepEqual(activities, ['on', 'off']);

  asked.length = 0;
  for (const [method, sender] of [['status', 'com.example.app'], ['status', 'com.example.app-1'], ['status', 'xcom.webos.lunasend-1'], ['delete', ''], ['networks', 'com.webos.lunasend-1'], ['connect', '']]) {
    assert.equal((await call(method, sender, { id: 'a' })).returnValue, false, method + ' from ' + sender);
  }
  for (const payload of [{ app: 5 }, { app: 'x'.repeat(201) }, { app: 'a', wait: -1 }, { app: 'a', wait: '5' }]) {
    assert.equal((await call('prepare', '', payload)).returnValue, false, JSON.stringify(payload));
  }
  assert.equal(asked.length, 0);
  assert.equal((await call('delete', 'io.github.nougat00.glasstunnel-1002', { id: 'a' })).returnValue, true, 'the app may ask for anything');
  assert.equal(started, 1);
  server.close();
  fs.rmSync(dir, { recursive: true });
  console.log('PASS service.cjs');
})().catch(e => { console.error(e); process.exit(1); });

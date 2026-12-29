const test = require('node:test');
const assert = require('node:assert/strict');
const {EventEmitter, once} = require('node:events');
const {PassThrough} = require('node:stream');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

// Exercise the real IPC handlers without elevating or modifying the host network.
function fixture(platform, listen = '127.0.0.1:51807') {
  const handlers = {};
  const calls = [];
  const child = new EventEmitter();
  Object.assign(child, {stdin: new PassThrough(), stdout: new PassThrough(), stderr: new PassThrough()});
  child.stdin.on('finish', () => child.emit('close', 0));
  const app = {
    isPackaged: true, setName() {}, on() {}, quit() {},
    requestSingleInstanceLock: () => false
  };
  const electron = {app,
    BrowserWindow: {fromWebContents: () => ({})},
    dialog: {showMessageBox: async () => ({response: 1})},
    ipcMain: {on() {}, handle: (name, fn) => { handlers[name] = fn; }}};
  const source = readFileSync(path.join(__dirname, '../main.cjs'), 'utf8');
  const context = {
    process: {platform, argv: [], resourcesPath: '/app/resources'},
    __dirname: '/app/resources/app', AbortSignal, setTimeout, clearTimeout, Buffer,
    require(name) {
      if (name === 'node:util') return {promisify: () => (binary, args) => {
        calls.push([binary, ...args]);
        const stdout = args[0] === 'ssh-fingerprint' ? 'SHA256:test' : 'WAY_UDP_PORT=31000\n';
        return Object.assign(Promise.resolve({stdout}), {child});
      }};
      if (name === 'node:path') return path.posix;
      if (name === 'electron') return electron;
      if (name === './server-error.cjs') return require('../server-error.cjs');
      if (name === 'node:fs/promises') return {access: async () => {}};
      if (name === 'node:child_process') return {
        execFile() {},
        spawn(file, args) {
          calls.push([file, ...args]);
          process.nextTick(() => child.emit('spawn'));
          return child;
        }
      };
      return require(name);
    },
    async fetch(route) {
      calls.push(route);
      const body = route === '/v1/profiles'
        ? [{name: 'test', server: '192.0.2.1', endpoints: ['192.0.2.1', '192.0.2.2']}]
        : {state: 'connected', listen};
      return {ok: true, json: async () => body};
    }
  };
  vm.runInNewContext(source + "\napi = ''; register();", context);
  return {handlers, child, calls};
}

for (const platform of ['win32', 'linux']) {
  test(platform + ' always waits for TUN even with the legacy proxy argument', async () => {
    const listen = platform === 'win32' ? '127.0.0.1:51807' : '127.0.0.1:43016';
    const {handlers, child, calls} = fixture(platform, listen);
    const launched = once(child, 'spawn');
    const connecting = handlers.connect(null, 'test', false);
    await launched;
    assert.deepEqual(calls.at(-1), platform === 'win32'
      ? ['/app/resources/bin/way.exe', 'tun-helper', '--proxy', listen, '192.0.2.1', '192.0.2.2']
      : ['/usr/bin/pkexec', '/app/resources/bin/way-linux', 'tun-helper', '--proxy', listen, '192.0.2.1', '192.0.2.2']);
    assert.equal((await handlers.status()).state, 'connecting');
    child.stdout.write('READY\n');
    await connecting;
    assert.equal((await handlers.status()).tunnel, true);
    await handlers.disconnect();
    assert.equal(calls.at(-1), '/v1/disconnect');
    assert.ok(child.stdin.writableEnded);
  });
}

test('invalid proxy addresses disconnect before starting the privileged helper', async () => {
  for (const listen of [null, '', '127.0.0.1:0', '127.0.0.1:65536', '192.0.2.1:8080']) {
    const {handlers, calls} = fixture('win32', listen);
    await assert.rejects(handlers.connect(null, 'test'), /локального прокси/);
    assert.deepEqual(calls, ['/v1/profiles', '/v1/connect', '/v1/disconnect']);
  }
});

test('permission refusal stops the proxy', async () => {
  const {handlers, child, calls} = fixture('win32');
  const launched = once(child, 'spawn');
  const connecting = handlers.connect(null, 'test');
  await launched;
  child.stderr.write('UAC cancelled');
  child.emit('exit', 1);
  child.emit('close', 1);
  await assert.rejects(connecting, /UAC cancelled/);
  assert.equal(calls.at(-1), '/v1/disconnect');
});

test('unexpected helper exit disconnects even with a hidden renderer', async () => {
  const {handlers, child, calls} = fixture('win32');
  const launched = once(child, 'spawn');
  const connecting = handlers.connect(null, 'test');
  await launched;
  child.stdout.write('READY\n');
  await connecting;
  child.emit('close', 1);
  assert.equal(calls.at(-1), '/v1/disconnect');
  assert.equal((await handlers.status()).state, 'error');
});

test('provision uses port 22, fingerprint confirmation and a password on stdin', async () => {
  const {handlers, child, calls} = fixture('win32');
  assert.equal(handlers['pick-key'], undefined);
  const settings = {host: '192.0.2.1', name: 'another', action: 'install', password: 'local-test-only', port: 2222};
  const result = await handlers.provision({}, settings);
  assert.equal(result.port, '31000');
  const args = calls.at(-1);
  assert.equal(args[1], 'provision');
  assert.equal(args[args.indexOf('-port') + 1], '22');
  assert.equal(args[args.indexOf('-host-key') + 1], 'SHA256:test');
  assert.ok(args.includes('-password-stdin'));
  assert.ok(!args.includes('-key') && !args.includes(settings.password));
  assert.equal(child.stdin.read().toString(), settings.password);
});

test('rejects duplicate names and empty passwords before contacting SSH', async () => {
  const {handlers, calls} = fixture('linux');
  const settings = {host: '192.0.2.1', name: 'TEST', action: 'install', password: 'local-test-only'};
  await assert.rejects(handlers.provision({}, settings), /уже есть/);
  await assert.rejects(handlers.provision({}, {...settings, name: 'new', password: ''}), /пароль/);
  assert.deepEqual(calls, ['/v1/profiles']);
});

const test = require('node:test');
const assert = require('node:assert/strict');
const {EventEmitter, once} = require('node:events');
const {PassThrough} = require('node:stream');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

// Exercise the real IPC handlers without elevating or modifying the host network.
function fixture(platform) {
  const handlers = {};
  const calls = [];
  const child = new EventEmitter();
  Object.assign(child, {stdin: new PassThrough(), stdout: new PassThrough(), stderr: new PassThrough()});
  child.stdin.on('finish', () => child.emit('close', 0));
  const app = {
    isPackaged: true, setName() {}, on() {}, quit() {},
    requestSingleInstanceLock: () => false
  };
  const electron = {app, ipcMain: {on() {}, handle: (name, fn) => { handlers[name] = fn; }}};
  const source = readFileSync(path.join(__dirname, '../main.cjs'), 'utf8');
  const context = {
    process: {platform, argv: [], resourcesPath: '/app/resources'},
    __dirname: '/app/resources/app', AbortSignal, setTimeout, clearTimeout, Buffer,
    require(name) {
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
        : {state: 'connected'};
      return {ok: true, json: async () => body};
    }
  };
  vm.runInNewContext(source + "\napi = ''; register();", context);
  return {handlers, child, calls};
}

for (const platform of ['win32', 'linux']) {
  test(platform + ' always waits for TUN even with the legacy proxy argument', async () => {
    const {handlers, child, calls} = fixture(platform);
    const launched = once(child, 'spawn');
    const connecting = handlers.connect(null, 'test', false);
    await launched;
    assert.deepEqual(calls.at(-1), platform === 'win32'
      ? ['/app/resources/bin/nox.exe', 'tun-helper', '192.0.2.1', '192.0.2.2']
      : ['/usr/bin/pkexec', '/app/resources/bin/nox-linux', 'tun-helper', '192.0.2.1', '192.0.2.2']);
    assert.equal((await handlers.status()).state, 'connecting');
    child.stdout.write('READY\n');
    await connecting;
    assert.equal((await handlers.status()).tunnel, true);
    await handlers.disconnect();
    assert.equal(calls.at(-1), '/v1/disconnect');
    assert.ok(child.stdin.writableEnded);
  });
}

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

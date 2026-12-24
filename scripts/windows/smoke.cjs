const {spawnSync} = require('node:child_process');
const path = require('node:path');
const assert = require('node:assert/strict');

const exe = path.resolve(__dirname, '../../dist/win-unpacked/Way.exe');
const run = spawnSync(exe, ['--smoke'], {encoding: 'utf8', windowsHide: true, timeout: 60000});
if (run.error) throw run.error;
assert.equal(run.status, 0, run.stderr || 'Way did not exit cleanly');
const result = JSON.parse(run.stdout.trim().split(/\r?\n/).at(-1));
assert.equal(result.state, 'stopped');
assert.ok(result.tun.driver && result.tun.helper && result.tun.policy);
console.log(result);

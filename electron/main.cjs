const {app, BrowserWindow, ipcMain, dialog} = require('electron');
const {randomBytes} = require('node:crypto');
const {spawn, execFile} = require('node:child_process');
const {promisify} = require('node:util');
const {createInterface} = require('node:readline');
const path = require('node:path');
const {access} = require('node:fs/promises');
const {mkdtempSync, rmSync} = require('node:fs');
const {tmpdir} = require('node:os');
const exec = promisify(execFile);
const {serverError} = require('./server-error.cjs');
const windows = process.platform === 'win32';
const bin = app.isPackaged ? path.join(process.resourcesPath, 'bin') : path.resolve(__dirname, '../bin');
const linuxBinary = path.join(bin, 'way-linux');
const binary = windows ? path.join(bin, 'way.exe') : linuxBinary;
const helper = app.isPackaged || windows ? binary : '/usr/local/libexec/way-linux';
app.setName('Way');
const smoke = process.argv.includes('--smoke');
if (smoke) {
  const tempProfile = mkdtempSync(path.join(tmpdir(), 'way-smoke-'));
  app.setPath('userData', tempProfile);
  // Chromium can still hold its profile files open during Windows shutdown.
  process.once('exit', () => {
    try { rmSync(tempProfile, {recursive: true, force: true}); } catch {}
  });
}
const token = randomBytes(32).toString('hex');
let daemon, api, tun, busy = false, quitting = false;

function waitForLine(child, accept, timeout = 10000) {
  return new Promise((resolve, reject) => {
    const lines = createInterface({input: child.stdout});
    const timer = setTimeout(() => finish(new Error('Истекло время ожидания.')), timeout);
    function finish(error, value) {
      clearTimeout(timer);
      lines.close();
      child.removeListener('error', failed);
      child.removeListener('exit', exited);
      if (error) reject(error); else resolve(value);
    }
    const failed = error => finish(error);
    const exited = code => finish(new Error(`Процесс завершился, код ${code}. Проверь права и наличие tun2socks.`));
    child.once('error', failed);
    child.once('exit', exited);
    lines.on('line', line => { if (accept(line)) finish(null, line); });
  });
}

async function startBackend() {
  daemon = spawn(binary, ['desktop-api'], {
    env: {...process.env, WAY_DESKTOP_TOKEN: token},
    windowsHide: true, stdio: ['pipe', 'pipe', 'inherit']
  });
  const address = await waitForLine(daemon, line => /^127\.0\.0\.1:\d+$/.test(line));
  api = `http://${address}`;
  daemon.once('exit', () => {
    if (quitting || smoke) return;
    dialog.showErrorBox('Way', 'Локальная служба Way остановилась. Запусти приложение заново.');
    app.quit();
  });
}

async function request(method, route, payload, timeout = 15000) {
  const res = await fetch(api + route, {
    method,
    headers: {Authorization: `Bearer ${token}`, 'Content-Type': 'application/json'},
    body: payload === undefined ? undefined : JSON.stringify(payload),
    signal: AbortSignal.timeout(timeout)
  });
  const body = await res.json();
  if (!res.ok) throw new Error(body.error || 'Ошибка Way');
  return body;
}

let tunnelError = '';
async function stopTunnel() {
  const current = tun;
  if (!current) return;
  current.stopping = true;
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('TUN не подтвердил отключение.')), 20000);
    current.once('close', code => {
      clearTimeout(timer);
      if (code && current.ready) reject(new Error('Ошибка при отключении TUN. Проверь сетевые маршруты.'));
      else resolve();
    });
    current.stdin.end();
  });
}

async function startTunnel(profile, listen) {
  const local = typeof listen === 'string' && /^127\.0\.0\.1:([1-9]\d{0,4})$/.exec(listen);
  if (!local || Number(local[1]) > 65535) throw new Error('Way не получил адрес локального прокси. Подключись заново.');
  const ready = await tunPrerequisites();
  if (!ready.helper || !ready.policy || !ready.driver) throw new Error(ready.message);
  if (quitting) throw new Error('Way закрывается.');
  const endpoints = [...new Set([profile.server, ...(profile.endpoints || [])])];
  const args = ['tun-helper', '--proxy', listen, ...endpoints];
  const child = spawn(windows ? helper : '/usr/bin/pkexec', windows ? args : [helper, ...args],
    {windowsHide: true, stdio: ['pipe', 'pipe', 'pipe']});
  tun = child;
  child.stdin.on('error', () => {});
  let stderr = '';
  child.stderr.on('data', chunk => { stderr = (stderr + chunk).slice(-2000); });
  child.once('close', () => {
    if (tun !== child) return;
    tun = undefined;
    if (!child.stopping && child.ready && !quitting) {
      tunnelError = 'Системный туннель остановился. Подключись заново.';
      request('POST', '/v1/disconnect').catch(() => {});
    }
  });
  try {
    await waitForLine(child, line => line === 'READY', 120000);
    if (tun !== child || child.stopping) throw new Error('TUN остановлен.');
    child.ready = true;
  } catch (error) {
    await stopTunnel().catch(() => {});
    throw new Error(stderr.trim() || error.message);
  }
}

async function exclusive(operation) {
  if (busy) throw new Error('Дождись завершения текущей операции.');
  busy = true;
  try { return await operation(); } finally { busy = false; }
}

async function tunPrerequisites() {
  const has = file => access(file, windows ? 0 : 1).then(() => true, () => false);
  const runtime = path.join(bin, 'runtime');
  const driver = windows
    ? await has(path.join(runtime, 'tun2socks.exe')) && await has(path.join(runtime, 'wintun.dll'))
    : app.isPackaged ? await has(path.join(runtime, 'tun2socks'))
      : await has('/usr/local/bin/tun2socks') || await has('/usr/bin/tun2socks');
  const installed = await has(helper);
  const policy = windows || await has('/usr/bin/pkexec');
  return {
    helper: installed, policy, driver,
    message: installed && policy && driver ? '' : windows ? 'Переустанови Way. Для подключения нужны Wintun и tun2socks.'
      : app.isPackaged ? 'Проверь установку Way и пакета pkexec.'
        : 'Установи pkexec и tun2socks, затем запусти ./setup-linux-tun.sh.'
  };
}

function register() {
  ipcMain.on('minimize', event => BrowserWindow.fromWebContents(event.sender)?.minimize());
  ipcMain.on('close', event => BrowserWindow.fromWebContents(event.sender)?.close());
  ipcMain.handle('tun-readiness', () => tunPrerequisites());
  ipcMain.handle('profiles', () => request('GET', '/v1/profiles'));
  ipcMain.handle('status', async () => {
    const status = await request('GET', '/v1/status');
    const tunnel = Boolean(tun?.ready && !tun.stopping);
    if (tunnelError) return {...status, state: 'error', error: tunnelError, tunnel};
    if (status.state === 'connected' && !tunnel) status.state = 'connecting';
    return {...status, tunnel};
  });
  ipcMain.handle('remove-profile', (_, name) => exclusive(async () => {
    if (typeof name !== 'string' || !/^[a-zA-Z0-9._-]{1,64}$/.test(name) || ['.', '..'].includes(name))
      throw new Error('Недопустимое имя профиля.');
    return request('DELETE', '/v1/profiles/' + encodeURIComponent(name));
  }));
  ipcMain.handle('test', (_, name) => request('POST', '/v1/test', {name}, 95000));
  ipcMain.handle('connect', (_, name) => exclusive(async () => {
    await stopTunnel();
    tunnelError = '';
    const profiles = await request('GET', '/v1/profiles');
    const profile = profiles.find(item => item.name === name);
    if (!profile) throw new Error('Профиль не найден.');
    try {
      // Engine.Start completes the remote handshake before returning.
      const status = await request('POST', '/v1/connect', {name}, 95000);
      if (status.state !== 'connected') throw new Error(status.error || 'Сервер не ответил.');
      await startTunnel(profile, status.listen);
    } catch (error) {
      await request('POST', '/v1/disconnect').catch(() => {});
      throw error;
    }
  }));
  ipcMain.handle('disconnect', () => exclusive(async () => {
    tunnelError = '';
    try { await stopTunnel(); } finally { await request('POST', '/v1/disconnect'); }
  }));
  ipcMain.handle('provision', (event, settings) => exclusive(async () => {
    const {host, name, password} = settings;
    if (!['install', 'upgrade'].includes(settings.action)) throw new Error('Выбери действие.');
    const upgradeFrom = settings.action === 'upgrade' ? settings.upgradeFrom : '';
    if (settings.action === 'upgrade' && !upgradeFrom) throw new Error('Выбери действующий профиль для обновления.');
    const port = 22;
    if (!/^[\da-z.:[\]-]{1,253}$/i.test(host) || host.startsWith('-') ||
        !/^[\w.-]{1,48}$/.test(name) || ['.', '..'].includes(name) || name.endsWith('.') ||
        typeof password !== 'string' || !password || Buffer.byteLength(password) > 4096)
      throw new Error('Проверь адрес VPS, имя профиля и пароль root.');
    const existing = await request('GET', '/v1/profiles');
    if (existing.some(p => p.name.toLowerCase() === name.toLowerCase()))
      throw new Error('Профиль с таким именем уже есть. Укажи другое имя.');
    const {stdout} = await exec(binary, ['ssh-fingerprint', '-host', host, '-port', String(port)],
      {windowsHide: true, timeout: 20000}).catch(serverError);
    const fingerprint = stdout.trim();
    const confirmed = await dialog.showMessageBox(BrowserWindow.fromWebContents(event.sender), {
      type: 'warning', title: 'Проверка сервера',
      message: `Подтверди отпечаток сервера ${host}`,
      detail: `${fingerprint}\nСверь отпечаток в панели VPS. ${upgradeFrom
        ? 'Служба перезапустится. В случае ошибки проверки Way восстановит прежний бинарник.'
        : 'Way создаст отдельную службу и выберет свободный UDP-порт. Другие профили продолжат работать.'}`,
      buttons: ['Отмена', upgradeFrom ? 'Совпадает, обновить' : 'Совпадает, добавить'], defaultId: 0, cancelId: 0
    });
    if (confirmed.response !== 1) return false;
    const args = ['provision', '-host', host, '-port', String(port), '-user', 'root',
      '-name', name, '-host-key', fingerprint, '-hop=', '-desktop', '-bin', linuxBinary];
    if (upgradeFrom) args.push('-upgrade-from', upgradeFrom);
    args.push('-password-stdin');
    const install = exec(binary, args, {windowsHide: true, timeout: 150000});
    install.child.stdin.on('error', () => {});
    install.child.stdin.end(password);
    const {stdout: output} = await install.catch(serverError);
    return {port: output.match(/^WAY_UDP_PORT=(\d+)\s*$/m)?.[1] || '443'};
  }));
}

if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.whenReady().then(async () => {
    await startBackend();
    register();
    const window = new BrowserWindow({
      show: !smoke || process.argv.includes('--preview'), width: 400, height: Math.min(700, require('electron').screen.getPrimaryDisplay().workAreaSize.height),
      frame: false, resizable: false, maximizable: false, fullscreenable: false, backgroundColor: '#111214',
      title: 'Way', icon: path.join(__dirname, 'way.png'), webPreferences: {backgroundThrottling: !smoke, preload: path.join(__dirname, 'preload.cjs'), sandbox: true,
        contextIsolation: true, nodeIntegration: false}
    });
    window.webContents.on('before-input-event', (event, key) => {
      if ((key.control && ['+', '=', '-', '0'].includes(key.key)) || key.key === 'F11') event.preventDefault();
    });
    window.webContents.setWindowOpenHandler(() => ({action: 'deny'}));
    window.webContents.on('will-navigate', event => event.preventDefault());
    app.on('second-instance', () => { if (window.isMinimized()) window.restore(); window.focus(); });
    await window.loadFile(path.join(__dirname, 'index.html'));
    if (smoke) {
      const result = await window.webContents.executeJavaScript(
        'Promise.all([window.way.status(), window.way.profiles(), window.way.readiness()]).then(([status, profiles, tun]) => ({state: status.state, profiles: profiles.length, tun, title: document.querySelector("h1").textContent, hasUpgrade: !!document.querySelector("#server-action option[value=upgrade]"), hasProtocol: !!document.querySelector("#protocol"), background: getComputedStyle(document.body).backgroundColor}))'
      );
      result.resizable = window.isResizable();
      result.size = window.getContentSize();
      for (const id of ['connection', 'servers', 'stats']) {
        await window.webContents.executeJavaScript(`document.querySelector('[data-panel="${id}"]').click()`);
        await new Promise(resolve => setTimeout(resolve, 450));
        result[id] = await window.webContents.executeJavaScript(`({
          visible: !document.getElementById('${id}').hidden,
          overflow: document.getElementById('${id}').scrollWidth > document.getElementById('${id}').clientWidth,
          country: !!document.querySelector('#flag').textContent && document.querySelector('#flag').textContent !== '🌐'
        })`);
        if (process.argv.includes('--preview')) {
          const image = await Promise.race([window.webContents.capturePage(), new Promise((_,reject) => setTimeout(() => reject(new Error('Preview timeout')),3000))]);
          require('node:fs').writeFileSync(path.join(__dirname,'../../way-'+id+'.png'),image.toPNG(),{mode:0o600});
        }
      }
      if (['connection', 'servers', 'stats'].some(id => !result[id].visible || result[id].overflow) ||
          !result.tun.helper || !result.tun.policy || !result.tun.driver || !result.hasUpgrade || !result.hasProtocol ||
          await window.webContents.executeJavaScript(`Boolean(document.querySelector('#tun, #setup-tun, [name="port"], [name="auth"], #key')) ||
            !document.querySelector('input[name="password"][required]') || !!document.querySelector('header').textContent.trim() || !document.querySelector('header .logo')`))
        throw new Error(JSON.stringify(result));
      console.log(JSON.stringify(result));
      quitting = true;
      daemon.kill();
      app.exit(0);
    }
  }).catch(error => {
    if (smoke) { console.error(error); daemon?.kill(); app.exit(1); return; }
    else dialog.showErrorBox('Way', error.message);
    app.quit();
  });
}
app.on('window-all-closed', () => app.quit());
app.on('before-quit', event => {
  if (quitting || !daemon) return;
  event.preventDefault();
  quitting = true;
  stopTunnel().catch(() => {}).finally(() => { daemon.kill(); app.quit(); });
});

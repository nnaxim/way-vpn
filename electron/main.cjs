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
const binary = path.resolve(__dirname, '../bin/nox-linux');
const helper = '/usr/local/libexec/nox-linux';
app.setName('Way');
const smoke = process.argv.includes('--smoke');
if (smoke) {
  const tempProfile = mkdtempSync(path.join(tmpdir(), 'way-smoke-'));
  app.setPath('userData', tempProfile);
  process.once('exit', () => rmSync(tempProfile, {recursive: true, force: true}));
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
    env: {...process.env, NOX_DESKTOP_TOKEN: token},
    stdio: ['ignore', 'pipe', 'inherit']
  });
  const address = await waitForLine(daemon, line => /^127\.0\.0\.1:\d+$/.test(line));
  api = `http://${address}`;
}

async function request(method, route, payload, timeout = 15000) {
  const res = await fetch(api + route, {
    method,
    headers: {Authorization: `Bearer ${token}`, 'Content-Type': 'application/json'},
    body: payload === undefined ? undefined : JSON.stringify(payload),
    signal: AbortSignal.timeout(timeout)
  });
  const body = await res.json();
  if (!res.ok) throw new Error(body.error || 'Ошибка NOX');
  return body;
}

async function stopTunnel() {
  const current = tun;
  if (!current) return;
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('TUN не подтвердил отключение.')), 8000);
    current.once('close', () => { clearTimeout(timer); resolve(); });
    current.stdin.end();
  });
}

async function startTunnel(profile) {
  try { await access(helper); } catch {
    throw new Error('Помощник TUN не установлен. Запусти ./setup-linux-tun.sh из папки NOX.');
  }
  const endpoints = [...new Set([profile.server, ...(profile.endpoints || [])])];
  const child = spawn('pkexec', [helper, 'tun-helper', ...endpoints],
    {stdio: ['pipe', 'pipe', 'pipe']});
  tun = child;
  child.stdin.on('error', () => {});
  let stderr = '';
  child.stderr.on('data', chunk => { stderr = (stderr + chunk).slice(-2000); });
  child.once('close', () => { if (tun === child) tun = undefined; });
  try {
    await waitForLine(child, line => line === 'READY', 90000);
  } catch (error) {
    child.stdin.end();
    if (stderr.includes('must be setuid root')) {
      throw new Error('Polkit не может повысить права в этом сеансе. Запусти NOX через ./start-electron.sh в обычном терминале Linux.');
    }
    throw new Error(stderr.trim() || error.message);
  }
}

async function exclusive(operation) {
  if (busy) throw new Error('Дождись завершения текущей операции.');
  busy = true;
  try { return await operation(); } finally { busy = false; }
}

async function tunPrerequisites() {
  const has = async file => access(file, 1).then(() => true, () => false);
  return {
    helper: await has(helper),
    policy: await has('/usr/bin/pkexec'),
    driver: await has('/usr/local/bin/tun2socks') || await has('/usr/bin/tun2socks')
  };
}

function register() {
  ipcMain.on('minimize', event => BrowserWindow.fromWebContents(event.sender)?.minimize());
  ipcMain.on('close', event => BrowserWindow.fromWebContents(event.sender)?.close());
  ipcMain.handle('tun-readiness', () => tunPrerequisites());
  ipcMain.handle('tun-setup', () => exclusive(async () => {
    const ready = await tunPrerequisites();
    if (!ready.policy || !ready.driver) throw new Error('Для TUN нужны pkexec и tun2socks.');
    await exec('/usr/bin/pkexec', ['/usr/bin/install', '-D', '-o', 'root', '-g', 'root',
      '-m', '0755', binary, helper], {timeout: 90000});
    return tunPrerequisites();
  }));
  ipcMain.handle('profiles', () => request('GET', '/v1/profiles'));
  ipcMain.handle('status', async () => ({...await request('GET', '/v1/status'), tunnel: Boolean(tun)}));
  ipcMain.handle('remove-profile', (_, name) => exclusive(async () => {
    if (typeof name !== 'string' || !/^[a-zA-Z0-9._-]{1,64}$/.test(name) || ['.', '..'].includes(name))
      throw new Error('Недопустимое имя профиля.');
    return request('DELETE', '/v1/profiles/' + encodeURIComponent(name));
  }));
  ipcMain.handle('test', (_, name) => request('POST', '/v1/test', {name}, 95000));
  ipcMain.handle('connect', (_, name, useTunnel) => exclusive(async () => {
    await stopTunnel();
    const profiles = await request('GET', '/v1/profiles');
    const profile = profiles.find(item => item.name === name);
    if (!profile) throw new Error('Профиль не найден.');
    await request('POST', '/v1/connect', {name});
    try {
      if (useTunnel) {
        const deadline = Date.now() + 12000;
        let status;
        do {
          status = await request('GET', '/v1/status');
          if (status.state === 'connected') break;
          await new Promise(resolve => setTimeout(resolve, 300));
        } while (Date.now() < deadline);
        if (status.state !== 'connected') throw new Error(status.error || 'Сервер не ответил.');
        await startTunnel(profile);
      }
    } catch (error) {
      await request('POST', '/v1/disconnect').catch(() => {});
      throw error;
    }
  }));
  ipcMain.handle('disconnect', () => exclusive(async () => {
    await stopTunnel();
    await request('POST', '/v1/disconnect');
  }));
  ipcMain.handle('pick-key', async () => {
    const result = await dialog.showOpenDialog({title: 'Закрытый SSH-ключ', properties: ['openFile']});
    return result.filePaths[0] || '';
  });
  ipcMain.handle('provision', (event, settings) => exclusive(async () => {
    const {host, name, key, password} = settings;
    const upgradeFrom = settings.action === 'upgrade' ? settings.upgradeFrom : '';
    if (settings.action === 'upgrade' && !upgradeFrom) throw new Error('Выбери действующий профиль для обновления.');
    const usePassword = settings.auth === "password";
    const credentialMissing = usePassword ? !password || Buffer.byteLength(password) > 4096 : !key;
    const port = Number(settings.port);
    if (!/^[\da-z.:[\]-]{1,253}$/i.test(host) || host.startsWith('-') ||
        !/^[\w.-]{1,48}$/.test(name) || credentialMissing || !Number.isInteger(port) || port < 1 || port > 65535)
      throw new Error('Проверь адрес, порт, имя профиля и данные входа SSH.');
    const {stdout} = await exec(binary, ['ssh-fingerprint', '-host', host, '-port', String(port)],
      {timeout: 20000}).catch(serverError);
    const fingerprint = stdout.trim();
    const confirmed = await dialog.showMessageBox(BrowserWindow.fromWebContents(event.sender), {
      type: 'warning', title: 'Проверка SSH-ключа',
      message: `Подтверди отпечаток сервера ${host}`,
      detail: `${fingerprint}\nСверь отпечаток в панели VPS. ${upgradeFrom
        ? 'Служба перезапустится. В случае ошибки проверки Way восстановит прежний бинарник.'
        : 'Way установит службу на UDP 443.'}`,
      buttons: ['Отмена', upgradeFrom ? 'Совпадает, обновить' : 'Совпадает, установить'], defaultId: 0, cancelId: 0
    });
    if (confirmed.response !== 1) return false;
    const args = ['provision', '-host', host, '-port', String(port), '-user', 'root',
      '-name', name, '-host-key', fingerprint, '-hop=', '-desktop'];
    if (upgradeFrom) args.push('-upgrade-from', upgradeFrom);
    if (usePassword) args.push('-password-stdin');
    else args.push('-key', key);
    const install = exec(binary, args, {timeout: 150000});
    install.child.stdin.on('error', () => {});
    install.child.stdin.end(usePassword ? password : undefined);
    await install.catch(serverError);
    return true;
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
        'Promise.all([window.nox.status(), window.nox.profiles(), window.nox.readiness()]).then(([status, profiles, tun]) => ({state: status.state, profiles: profiles.length, tun, title: document.querySelector("h1").textContent, hasUpgrade: !!document.querySelector("#server-action option[value=upgrade]"), hasProtocol: !!document.querySelector("#protocol"), background: getComputedStyle(document.body).backgroundColor}))'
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
      console.log(JSON.stringify(result));
      daemon.kill();
      app.exit(0);
    }
  }).catch(error => {
    if (smoke) { console.error(error); process.exitCode = 1; }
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

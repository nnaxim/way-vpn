const $ = id => document.getElementById(id);
$('min').onclick = window.way.minimize;
$('close').onclick = window.way.close;
$('message').onclick = () => message('');
for (let i=0; i<96; i++) {
  const tick = document.createElementNS('http://www.w3.org/2000/svg','path');
  tick.setAttribute('d', i%8 ? 'M120 4v5' : 'M120 2v10');
  tick.setAttribute('transform', 'rotate(' + i*3.75 + ' 120 120)');
  $('ticks').append(tick);
}
const regions = new Intl.DisplayNames(['ru'], {type:'region'});
const flag = code => code ? String.fromCodePoint(...Array.from(code, c => c.charCodeAt(0)+127397)) : '🌐';
let connecting = false, timer;
let profiles = [], state = 'stopped', locked = false;
let operation = 0, prerequisites;
const versionLabel = version => ({1:'1', 2:'2', 3:'3.0', 31:'3.1',32:'3.2'})[version] || 'Нет данных';
const labels = {stopped:'Отключено', connecting:'Подключение', connected:'Подключено', error:'Ошибка'};
function message(text, error = false) {
  clearTimeout(timer);
  if (text && !error && !text.endsWith("…")) timer = setTimeout(() => message(''), 4500);
  const box = $('message');
  box.textContent = text;
  box.dataset.error = error;
  box.hidden = !text;
}
function selected() {
  return profiles.find(profile => profile.name === $('profiles').value);
}
function refreshSelection() {
  const profile = selected();
  const code = profile?.country;
  $('flag').textContent = flag(code);
  $('country').textContent = code ? regions.of(code) : profile?.name || 'Добавить сервер';
  $('profile-title').textContent = code ? profile.name : profile?.server || 'Настройка VPS';
  $('open-vps').hidden = !profile || profile.version === 32;
  $('profiles').hidden = !profile;
  $('protocol').textContent = versionLabel(profile?.version);
  $('endpoint').textContent = profile ? [profile.server, profile.udpPort && 'UDP ' + profile.udpPort].filter(Boolean).join(' · ') : 'Добавь VPS';
  const connected = state === 'connected' || state === 'connecting';
  const phase = connecting ? 'connecting' : state;
  $('connection').dataset.state = phase;
  $('badge').textContent = labels[phase] || phase;
  $('hint').textContent = connecting ? (connected ? 'Отключение…' : 'Устанавливаем соединение…') :
    state === 'connected' ? 'Системный туннель активен' :
    profile ? 'Нажми для подключения' : 'Сначала добавь сервер';
  $('connect').setAttribute('aria-label', connected ? 'Отключить' : 'Подключить');
  $('connect').setAttribute('aria-pressed', String(connected));
  const needsTun = !prerequisites ||
    (!prerequisites.helper || !prerequisites.driver || !prerequisites.policy);
  $('connect').disabled = locked || (!connected && (!profile || needsTun));
  $('tun-note').hidden = !prerequisites || !needsTun;
  $('tun-note').textContent = prerequisites?.message || '';
  $('test').disabled = locked || !profile;
  $('provision-submit').disabled = locked;
  $('profiles').disabled = locked || connected;
  for (const button of $('saved').querySelectorAll('button')) {
    const active = connected && button.value === profile?.name;
    button.disabled = locked || active;
    button.title = active ? 'Сначала отключи этот профиль' : 'Удалить профиль';
  }
}
async function loadProfiles(preferred = $('profiles').value || localStorage.getItem('way-profile')) {
  $('diagnostics').hidden = true;
  profiles = await window.way.profiles();
  const previous = $('upgrade-source').value;
  $('upgrade-source').replaceChildren(...profiles.map(({name,country}) => new Option(flag(country) + '  ' + name, name)));
  if (profiles.some(profile => profile.name === previous)) $('upgrade-source').value = previous;
  $('profiles').replaceChildren(...profiles.map(({name,country}) => new Option(flag(country) + '  ' + name, name)));
  if (profiles.some(profile => profile.name === preferred)) $('profiles').value = preferred;
  if (selected()) localStorage.setItem('way-profile', selected().name);
  else localStorage.removeItem('way-profile');
  $('server-action').options[1].disabled = !profiles.length;
  if ($('server-action').value === 'upgrade' && !profiles.some(p => p.name === previous)) {
    if (!profiles.length) $('server-action').value = 'install';
    $('server-action').onchange();
  }
  $('saved').replaceChildren(...profiles.map(profileRow));
  refreshSelection();
}
function bytes(n) {
  if (n < 1024) return `${n || 0} Б`;
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} КиБ`;
  return `${(n / 1024 ** 2).toFixed(1)} МиБ`;
}
async function refreshStatus() {
  const snapshot = operation;
  const status = await window.way.status();
  if (snapshot !== operation || locked) return;
  state = status.state;
  if (['connected','connecting'].includes(state) && status.profile && profiles.some(profile => profile.name === status.profile))
    $('profiles').value = status.profile;
  if (state === 'error' && status.error) message(status.error, true);
  $('badge').dataset.state = state;
  $('badge').title = status.error || '';
  $('down').textContent = bytes(status.down_bytes);
  $('up').textContent = bytes(status.up_bytes);
  $('hello').textContent = state === 'connected' && status.hello_rtt_ms ? `${status.hello_rtt_ms} мс` : 'Нет данных';
  $('transport').textContent = status.transport?.toUpperCase() || 'Нет данных';
  refreshSelection();
}
async function perform(action, pending) {
  if (locked) return;
  locked = true;
  operation++;
  refreshSelection();
  message(pending);
  try {
    await action();
    if ($('message').textContent === pending) message('');
  } catch (error) {
    message(error.message.replace(/^Error invoking remote method '[^']+': Error: /, ''), true);
  } finally {
    locked = false;
    operation++;
    refreshSelection();
    await refreshStatus().catch(() => {});
  }
}
function showPanel(panel) {
  const ids = ['connection','servers','stats'];
  const old = ids.findIndex(id => !$(id).hidden);
  if (ids[old] === panel) return;
  for (const id of ids) $(id).hidden = id !== panel;
  $(panel).animate([{opacity:0,transform:'translateX('+(ids.indexOf(panel)>old?18:-18)+'px)'},{opacity:1,transform:'none'}],
    {duration: matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 300, easing:'cubic-bezier(.2,.8,.2,1)'});
  for (const button of document.querySelectorAll('.nav'))
    button.classList.toggle('active', button.dataset.panel === panel);
}
for (const button of document.querySelectorAll('.nav'))
  button.onclick = () => showPanel(button.dataset.panel);
document.querySelector('.choice').onclick = () => { if (!selected()) showPanel('servers'); };
$('profiles').onchange = () => {
  $('diagnostics').hidden = true;
  localStorage.setItem('way-profile', $('profiles').value);
  refreshSelection();
};
$('open-vps').onclick = () => {
  if (selected()) {
    $('server-action').value = 'upgrade';
    $('upgrade-source').value = selected().name;
    $('provision').elements.host.value = selected().server;
    $('provision').elements.name.value = selected().name.slice(0,45) + '-32';
    $('server-action').onchange();
  }
  showPanel('servers');
  $('servers').scrollTop = 0;
};
$('connect').onclick = () => {
  const active = ['connected','connecting'].includes(state);
  connecting = true;
  return perform(() => active ? window.way.disconnect() :
    window.way.connect(selected().name), '')
    .finally(() => { connecting = false; refreshSelection(); });
};
$('test').onclick = () => perform(async () => {
  const results = await window.way.test(selected().name);
  $('diagnostics').hidden = false;
  $('diagnostics').textContent = results.map(row => row.ok ?
    `${row.transport.toUpperCase()} · ${row.rtt_ms} мс · ↓ ${row.down_mbps.toFixed(1)} / ↑ ${row.up_mbps.toFixed(1)} Мбит/с` :
    `${row.transport.toUpperCase()} · ${row.error || 'Сервер не ответил'}`).join('\n');
}, 'Проверка соединения…');
function profileRow({name, country, version, udpPort}) {
  const row = document.createElement('div');
  row.innerHTML = '<span></span><div class="place"><b></b><small></small></div><button><svg viewBox="0 0 24 24"><path d="M4 6h16M9 6V3h6v3M6 6l1 14h10l1-14M10 10v6m4-6v6"/></svg></button>';
  row.querySelector('span').textContent = flag(country);
  row.querySelector('b').textContent = name;
  row.querySelector('small').textContent = [country && regions.of(country), 'Way ' + versionLabel(version), udpPort && 'UDP ' + udpPort].filter(Boolean).join(' · ');
  const button = row.querySelector('button');
  button.value = name;
  button.setAttribute('aria-label', 'Удалить профиль ' + name);
  button.onclick = () => {
    $('remove-name').textContent = name;
    $('remove-dialog').showModal();
  };
  return row;
}
$('cancel-remove').onclick = () => $('remove-dialog').close();
$('confirm-remove').onclick = () => {
  const name = $('remove-name').textContent;
  $('remove-dialog').close();
  return perform(async () => {
    await window.way.removeProfile(name);
    await loadProfiles();
    message('Профиль удалён');
  }, 'Удаление профиля…');
};
$('server-action').onchange = () => {
  const upgrade = $('server-action').value === 'upgrade';
  $('upgrade-field').hidden = !upgrade;
  $('provision-submit').textContent = upgrade ? 'Обновить сервер' : 'Добавить профиль';
  if (upgrade) {
    const current = profiles.find(profile => profile.name === $('upgrade-source').value);
    const form = $('provision');
    if (current) {
      form.elements.host.value = current.server;
      form.elements.name.value = current.name.slice(0,45) + '-32';
    }
  } else {
    $('provision').elements.host.value = '';
    $('provision').elements.name.value = '';
  }
};
$('upgrade-source').onchange = $('server-action').onchange;
$('provision').onsubmit = event => {
  event.preventDefault();
  const settings = Object.fromEntries(new FormData(event.currentTarget));
  settings.host = settings.host.trim();
  settings.name = settings.name.trim();
  event.currentTarget.elements.password.value = '';
  return perform(async () => {
    if (profiles.some(p => p.name.toLowerCase() === settings.name.toLowerCase()))
      throw new Error('Профиль с таким именем уже есть. Укажи другое имя.');
    const result = await window.way.provision(settings);
    if (!result) return;
    event.target.elements.name.value = '';
    await loadProfiles(settings.name);
    showPanel('connection');
    message(settings.action === 'upgrade' ? 'Сервер обновлён. Проверка Way 3.2 пройдена.' : `Профиль добавлен. Разреши UDP ${result.port} в панели VPS.`);
  }, settings.action === 'upgrade' ? 'Обновление сервера…' : 'Создание профиля…');
};
Promise.all([loadProfiles(), window.way.readiness()]).then(([, ready]) => { prerequisites = ready; refreshSelection(); return refreshStatus(); }).catch(error => message(error.message, true));
setInterval(() => { if (!document.hidden) refreshStatus().catch(() => {}); }, 1300);

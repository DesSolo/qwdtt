'use strict';

const $ = id => document.getElementById(id);
let token = '';
let polling;
let pending;
let layout = '';
let host = location.hostname.replace(/^\[|\]$/g, '');

function element(tag, text, className = '') {
  const node = document.createElement(tag);
  node.textContent = text;
  node.className = className;
  return node;
}

function button(text, action, style) {
  const node = element('button', text, style);
  node.type = 'button';
  node.onclick = action;
  return node;
}

function field(title, name, value = '', type = 'text') {
  const label = element('label', title);
  const input = document.createElement('input');
  input.name = name;
  input.type = type;
  input.value = value;
  input.required = name !== 'vk_hash';
  if (name === 'days') {
    input.min = 1;
    input.max = 365;
  }
  label.append(input);
  return label;
}

async function api(path, body, signal) {
  const response = await fetch('/admin/' + path, {
    signal,
    method: body ? 'POST' : 'GET',
    headers: { Authorization: 'Bearer ' + token },
    body: body && new URLSearchParams(body),
    redirect: 'error'
  });
  if (response.status === 401) {
    token = '';
    clearInterval(polling);
    polling = null;
    layout = '';
    $('modal').close();
    $('list').replaceChildren();
    $('dashboard').hidden = $('logout').hidden = true;
    $('login').hidden = false;
    throw Error('Проверьте токен. После пяти ошибок вход блокируется на 5 минут.');
  }
  if (!response.ok) {
    const data = await response.json();
    if (data.error === 'persistence failed') throw Error('Изменение применено в памяти, но запись на диск не удалась. Проверьте сервер.');
    throw Error({
      400: 'Проверьте данные. Адрес указывается без схемы и порта.',
      404: 'Запись удалена, заблокирована или истекла. Обновите список.',
      409: 'Лимит доступов исчерпан. Обновите список.',
      422: 'Профиль слишком длинный для QR-кода. Сократите имя или список хешей.'
    }[response.status] || 'Ошибка сервера. Обновите список.');
  }
  return response.json();
}

async function run(action) {
  pending?.abort();
  $('error').textContent = $('warning').textContent = '';
  const controls = document.querySelectorAll('button:enabled');
  controls.forEach(control => control.disabled = true);
  try {
    await action();
  } catch (e) {
    $($('modal').open ? 'warning' : 'error').textContent =
      e instanceof TypeError ? 'Ошибка соединения. Обновите список.' : e.message;
  } finally {
    controls.forEach(control => control.disabled = false);
    $('create').disabled = !$('limit').hidden;
  }
}

function dialog(title, fields, submit, action) {
  $('title').textContent = title;
  $('fields').replaceChildren(...fields);
  $('warning').textContent = '';
  $('submit').textContent = submit;
  $('submit').hidden = false;
  $('cancel').textContent = 'Отмена';
  $('edit').onsubmit = event => {
    event.preventDefault();
    run(() => action(Object.fromEntries(new FormData(event.target))));
  };
  $('modal').showModal();
}

function change(title, fields, action, params = {}) {
  dialog(title, fields, action === '/delete' ? 'Удалить' : 'Сохранить', async data => {
    await api('passwords' + action, {...params, ...data});
    $('modal').close();
    await refresh();
  });
}

function share(entry) {
  dialog(entry.label, [
    field('Публичный IP или домен сервера без порта', 'host', host),
    element('p', 'Укажите адрес, доступный клиенту. Порт DTLS берётся из настроек сервера.')
  ], 'Показать профиль', async data => {
    const result = await api('profile', {host: data.host, password: entry.password});
    host = data.host;
    const image = new Image();
    image.alt = 'QR-код профиля';
    image.src = 'data:image/png;base64,' + result.qr;
    const link = document.createElement('textarea');
    link.readOnly = true;
    link.value = result.link;
    link.rows = 4;
    link.setAttribute('aria-label', 'Ссылка для импорта');
    const copy = button('Скопировать ссылку', async () => {
      try {
        await navigator.clipboard.writeText(result.link);
        copy.textContent = 'Скопировано';
      } catch {
        link.select();
        $('warning').textContent = 'Скопируйте выделенную ссылку вручную.';
      }
    });
    $('fields').replaceChildren(image, link, element('p', 'QR-код и ссылка содержат пароль. Передайте их только владельцу.'), copy);
    $('submit').hidden = true;
    $('cancel').textContent = 'Закрыть';
  });
}

const decimal = new Intl.NumberFormat('ru', {maximumFractionDigits: 1});

function bytes(value) {
  const units = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return decimal.format(value) + ' ' + units[unit];
}

function updateStats(item, entry) {
  const status = item.querySelector('.status');
  if (status) status.textContent = entry.active_devices ? 'В сети' : 'Разрешён';
  const [down, up, last] = item.querySelectorAll('.metrics dd');
  down.textContent = bytes(entry.down_bytes) + ' · ' + bytes(entry.down_bytes_per_second) + '/с';
  up.textContent = bytes(entry.up_bytes) + ' · ' + bytes(entry.up_bytes_per_second) + '/с';
  last.textContent = entry.last_activity
    ? new Date(entry.last_activity * 1000).toLocaleString('ru') : 'Нет данных';
}

function card(entry) {
  const {password, label, is_deactivated: blocked} = entry;
  const item = element('article', '', 'card');
  const top = element('div', '', 'row');
  top.append(element('h3', label || 'Без имени'), element('span',
    blocked ? 'Заблокирован' : entry.active_devices ? 'В сети' : 'Разрешён',
    blocked ? 'bad' : 'status'));
  const end = entry.expires_at ? 'До ' + new Date(entry.expires_at * 1000).toLocaleString('ru') : 'Бессрочно';
  const actions = element('div', '', 'row');
  if (!blocked) actions.append(button('Ссылка и QR', () => share(entry), 'primary'));
  actions.append(
    button('Изменить срок', () => change(label, [field('Дней с текущего момента', 'days', 30, 'number')], '/update', {password})),
    button(blocked ? 'Разблокировать' : 'Заблокировать', () => change(label,
      [element('p', blocked ? 'Разрешить подключение?' : 'Отключить клиента и запретить подключение?')],
      blocked ? '/activate' : '/deactivate', {password})),
    button('Удалить', () => change(label, [element('p', 'Удалить доступ навсегда? Ссылка перестанет работать.')], '/delete', {password}), 'bad')
  );
  const metrics = element('dl', '', 'metrics');
  for (const title of ['↓ Скачано', '↑ Отправлено', 'Последняя активность']) {
    const group = element('div', '');
    group.append(element('dt', title), element('dd', ''));
    metrics.append(group);
  }
  item.append(top, element('p', end + ' · Устройств ' + (entry.device_ids || []).length + ' из ' + entry.max_devices), metrics, actions);
  for (const device_id of entry.device_ids || []) {
    const row = element('div', '', 'row');
    row.append(element('code', device_id), button('Отвязать', () => change(label,
      [element('p', 'Отвязать устройство ' + device_id + '? Старая ссылка останется действительной.')],
      '/unbind-device', {password, device_id})));
    item.append(row);
  }
  return item;
}

async function poll() {
  if (pending || $('refresh').disabled) return;
  pending = new AbortController();
  const timeout = setTimeout(() => pending.abort(), 4500);
  try {
    await refresh(pending.signal);
  } catch (e) {
    if (!token) $('error').textContent = e.message;
    else if (!$('refresh').disabled) $('sync').textContent = 'Данные устарели. Повторяем запрос каждые 5 с.';
  } finally {
    clearTimeout(timeout);
    pending = null;
  }
}

async function refresh(signal) {
  const {passwords, limit} = await api('passwords', null, signal);
  if (signal?.aborted) return;
  polling ??= setInterval(poll, 5000);
  $('sync').textContent = 'Обновлено в ' + new Date().toLocaleTimeString('ru') + ' · Автообновление каждые 5 с';
  $('login').hidden = true;
  $('dashboard').hidden = $('logout').hidden = false;
  $('count').textContent = passwords.length + ' из ' + limit;
  $('create').disabled = passwords.length >= limit;
  $('limit').hidden = passwords.length < limit;
  passwords.sort((a,b) => a.label.localeCompare(b.label, 'ru', {numeric:true}));
  // При изменении счётчиков сохраняем фокус на кнопках и открытый диалог.
  const next = JSON.stringify(passwords.map(p => [p.password, p.label, p.expires_at,
    p.is_deactivated, p.max_devices, p.device_ids]));
  if (layout !== next) {
    $('list').replaceChildren(...passwords.map(card));
    if (!passwords.length) $('list').append(element('p', 'Создайте первый доступ для одного устройства.'));
    layout = next;
  }
  passwords.forEach((entry, i) => updateStats($('list').children[i], entry));
}

$('login').onsubmit = event => {
  event.preventDefault();
  token = $('token').value.trim();
  $('token').value = '';
  run(refresh);
};
$('logout').onclick = () => location.reload();
$('refresh').onclick = () => run(refresh);
$('modal').oncancel = event => {
  if ($('cancel').disabled) event.preventDefault();
};
$('cancel').onclick = () => $('modal').close();
$('modal').onclose = () => {
  $('fields').replaceChildren();
  $('edit').onsubmit = null;
};
$('create').onclick = () => change('Новый доступ', [
  field('Имя', 'label'), field('Срок в днях', 'days', 30, 'number'),
  field('Хеши VK через запятую (необязательно)', 'vk_hash'),
  element('p', 'Один доступ для одного устройства.')
], '');

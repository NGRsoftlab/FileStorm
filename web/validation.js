(() => {
  'use strict';

  const API = '/api/v1/validation';
  const $ = (id) => document.getElementById(`v-${id}`);
  const form = $('settings');
  const field = (name) => form.elements.namedItem(name);
  const versions = ['Office2007', 'Office2010', 'Office2013', 'Office2016', 'Office2019', 'Office2021', 'Microsoft365'];
  const labels = {
    valid: 'Валиден', invalid: 'Невалиден', error: 'Ошибка', waiting: 'Ожидает',
    unsupported: 'Не поддерживается', password_required: 'Нужен пароль', skipped: 'Пропущен',
  };
  const numberFields = ['port', 'workers', 'timeout_seconds', 'max_file_mb', 'settle_seconds', 'interval_seconds'];
  const textFields = ['name', 'host', 'username', 'auth_method', 'fingerprint', 'pdf_mode'];
  const boolFields = ['recursive', 'pdf_enabled', 'office_enabled', 'auto_enabled'];
  const secretFields = ['password', 'private_key', 'passphrase'];
  const PAGE_SIZE = 50;
  const state = {
    authorized: false, authBusy: false, busy: false, config: null, dirty: false,
    status: null, results: [], resultsLoaded: false, statusTime: null, resultsTime: null,
    stale: true, page: 0, tab: 'overview', pollTimer: null, pollPromise: null,
    controllers: new Map(), epoch: 0, detailId: null,
  };

  class APIError extends Error {
    constructor(message, status = 0) { super(message); this.status = status; }
  }
  const asText = (value) => value == null ? '—' : typeof value === 'object' ? JSON.stringify(value, null, 2) : String(value);
  const el = (tag, text, className) => {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = asText(text);
    if (className) node.className = className;
    return node;
  };
  const dateText = (value) => {
    if (!value || String(value).startsWith('0001-')) return '—';
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? asText(value) : date.toLocaleString('ru-RU');
  };
  const sizeText = (value) => {
    if (value == null || !Number.isFinite(Number(value))) return '—';
    const size = Number(value);
    return size < 1024 ? `${size} Б` : size < 1048576 ? `${(size / 1024).toFixed(1)} КБ` : `${(size / 1048576).toFixed(1)} МБ`;
  };
  function badge(status) {
    return el('span', labels[status] || status || 'Нет статуса', `v-badge${Object.hasOwn(labels, status) ? ` v-${status}` : ''}`);
  }
  function pair(parent, title, value) {
    const item = el('div');
    item.append(el('dt', title), el('dd', value));
    parent.append(item);
  }
  function notice(message, error = false) {
    $('notice').textContent = message;
    $('notice').hidden = !message;
    $('notice').classList.toggle('v-error', error);
  }
  function clearSecrets() {
    $('token').value = '';
    secretFields.forEach((name) => { field(name).value = ''; });
  }
  function abortScope(scope) {
    for (const [controller, kind] of state.controllers) if (!scope || kind === scope) controller.abort();
  }
  function stopPolling() {
    clearTimeout(state.pollTimer);
    state.pollTimer = null;
    abortScope('poll');
  }
  function showAuth(message, disabled = false) {
    state.epoch += 1;
    state.authorized = false;
    stopPolling();
    abortScope();
    state.config = null;
    state.status = null;
    state.results = [];
    state.resultsLoaded = false;
    state.statusTime = null;
    state.resultsTime = null;
    state.dirty = false;
    state.detailId = null;
    state.busy = false;
    state.stale = true;
    clearSecrets();
    form.reset();
    $('folders').replaceChildren();
    $('results-body').replaceChildren();
    $('detail-meta').replaceChildren();
    $('detail-checks').replaceChildren();
    $('test-result').hidden = true;
    $('fingerprint-observed').hidden = true;
    $('details').close();
    $('app').hidden = true;
    $('auth').hidden = false;
    $('logout').hidden = true;
    $('auth-message').textContent = message;
    $('login-button').disabled = disabled;
    $('token').disabled = disabled;
    $('connection').textContent = disabled ? 'Доступ отключён' : 'Нет сессии';
    syncControls();
  }

  // One controller per request; polling owns a separate abort scope from mutations.
  async function request(path, { method = 'GET', body, scope = 'action', blob = false, timeout = 30000 } = {}) {
    const controller = new AbortController();
    state.controllers.set(controller, scope);
    let timedOut = false;
    const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeout);
    try {
      const response = await fetch(`${API}${path}`, {
        method, credentials: 'same-origin', mode: 'same-origin', cache: 'no-store',
        headers: body === undefined ? { Accept: blob ? 'text/csv' : 'application/json' } : { Accept: 'application/json', 'Content-Type': 'application/json' },
        ...(body === undefined ? {} : { body: JSON.stringify(body) }), signal: controller.signal,
      });
      if (!response.ok) {
        let data;
        try { data = await response.json(); } catch { /* An upstream proxy may return non-JSON errors. */ }
        const error = new APIError(data?.error || `Ошибка HTTP ${response.status}`, response.status);
        if (response.status === 401 && state.authorized) showAuth('Сессия истекла. Введите токен администратора.');
        if (response.status === 503 && path === '/session') showAuth(`Авторизация отключена на сервере (503). ${data?.error || 'Проверьте переменную окружения токена администратора.'}`, true);
        throw error;
      }
      if (blob) return await response.blob();
      const text = await response.text();
      if (!text) return null;
      try { return JSON.parse(text); } catch { throw new APIError('Сервер вернул некорректный JSON.', response.status); }
    } catch (error) {
      if (timedOut) throw new APIError('Сервер не ответил вовремя. Результат операции неизвестен; обновите данные перед повтором.');
      if (error.name === 'AbortError' || error instanceof APIError) throw error;
      throw new APIError('Нет связи с сервером. Проверьте подключение.');
    } finally {
      clearTimeout(timer);
      state.controllers.delete(controller);
    }
  }

  function syncControls() {
    const blocked = state.busy || !state.authorized;
    $('settings-fields').disabled = blocked || !state.config;
    $('scan').disabled = blocked || state.stale || !state.config || !state.status || state.status.running || !state.status.worker_available;
    $('cancel').disabled = blocked || !state.status?.running;
    $('refresh').disabled = blocked || !!state.pollPromise;
    $('export').disabled = blocked;
    $('config-reload').disabled = blocked;
    $('add-folder').disabled = document.querySelectorAll('[name="folder"]').length >= 20;
    $('logout').disabled = state.busy;
    document.querySelectorAll('[data-retry]').forEach((button) => { button.disabled = blocked || state.stale || !state.status?.worker_available; });
    $('dirty').textContent = state.dirty ? 'Есть несохранённые изменения' : '';
  }
  function markDirty() {
    state.dirty = true;
    $('config-state').textContent = 'Изменён';
    syncControls();
  }
  function syncConditionalFields() {
    const key = field('auth_method').value === 'key';
    $('password-field').hidden = key;
    field('password').disabled = key;
    $('key-fields').hidden = !key;
    field('private_key').disabled = !key;
    field('passphrase').disabled = !key;
    field('pdf_mode').disabled = !field('pdf_enabled').checked;
    const checks = [...document.querySelectorAll('[name="office_versions"]')];
    checks.forEach((input) => { input.disabled = !field('office_enabled').checked; });
    $('office-all').disabled = !field('office_enabled').checked;
    const count = checks.filter((input) => input.checked).length;
    $('office-all').checked = count === versions.length;
    $('office-all').indeterminate = count > 0 && count < versions.length;
  }
  function pinChanged() {
    return !state.config || ['host', 'port', 'fingerprint'].some((name) => String(state.config[name] ?? '') !== field(name).value.trim());
  }
  function syncPin() {
    $('pin-confirm-label').hidden = !pinChanged();
    $('pin-confirm').required = pinChanged();
  }
  function addFolder(value = '') {
    const row = el('div', undefined, 'v-folder-row');
    const label = el('label', 'Путь на сервере');
    const input = el('input');
    input.name = 'folder'; input.required = true; input.value = value; input.spellcheck = false;
    label.append(input);
    const remove = el('button', undefined, 'v-icon');
    remove.type = 'button'; remove.title = 'Удалить папку'; remove.setAttribute('aria-label', 'Удалить папку');
    const icon = el('img'); icon.src = '/icons/trash-2.svg'; icon.alt = ''; remove.append(icon);
    remove.addEventListener('click', () => { row.remove(); markDirty(); });
    row.append(label, remove); $('folders').append(row);
    return input;
  }
  function fillConfig(config) {
    if (!config || typeof config !== 'object' || Array.isArray(config)) throw new APIError('Некорректный ответ конфигурации.');
    // Keep only non-secret fields in memory, even if a server mistakenly returns credentials.
    state.config = Object.fromEntries([...textFields, ...numberFields, ...boolFields, 'folders', 'office_versions', 'has_password', 'has_private_key', 'has_passphrase'].map((name) => [name, config[name]]));
    [...textFields, ...numberFields].forEach((name) => { field(name).value = config[name] ?? ''; });
    boolFields.forEach((name) => { field(name).checked = config[name] === true; });
    secretFields.forEach((name) => { field(name).value = ''; });
    $('password-hint').textContent = config.has_password ? 'Пароль сохранён. Пустое поле оставит его без изменений.' : 'Пароль не сохранён.';
    $('key-hint').textContent = config.has_private_key ? 'Ключ сохранён. Пустое поле оставит его без изменений.' : 'Ключ не сохранён.';
    $('passphrase-hint').textContent = config.has_passphrase ? 'Пароль ключа сохранён. Пустое поле оставит его без изменений.' : 'Необязательно для незашифрованного ключа.';
    $('folders').replaceChildren();
    (Array.isArray(config.folders) ? config.folders : []).forEach((path) => addFolder(path));
    document.querySelectorAll('[name="office_versions"]').forEach((input) => { input.checked = Array.isArray(config.office_versions) && config.office_versions.includes(input.value); });
    state.dirty = false;
    $('pin-confirm').checked = false;
    $('fingerprint-observed').hidden = true;
    $('test-result').hidden = true;
    $('config-state').textContent = 'Сохранён на сервере';
    syncPin(); syncConditionalFields(); syncControls();
  }
  async function loadConfig() {
    $('config-state').textContent = 'Загрузка…';
    try { fillConfig(await request('/config')); }
    catch (error) {
      if (error.name !== 'AbortError' && state.authorized) { $('config-state').textContent = 'Не удалось загрузить'; notice(error.message, true); }
      throw error;
    }
  }
  function serializeConfig() {
    if (!form.reportValidity()) return null;
    const config = {};
    textFields.forEach((name) => { config[name] = field(name).value.trim(); });
    numberFields.forEach((name) => { config[name] = Number(field(name).value); });
    boolFields.forEach((name) => { config[name] = field(name).checked; });
    secretFields.forEach((name) => { config[name] = field(name).disabled ? '' : field(name).value; });
    config.folders = [...new Set([...document.querySelectorAll('[name="folder"]')].map((input) => input.value.trim()).filter(Boolean))];
    config.office_versions = [...document.querySelectorAll('[name="office_versions"]:checked')].map((input) => input.value);
    const missing = !config.name || !config.host || !config.username;
    if (missing) { notice('Укажите название, адрес сервера и пользователя.', true); return null; }
    if (!config.folders.length || config.folders.length > 20) { notice('Укажите от 1 до 20 папок.', true); return null; }
    if (!config.pdf_enabled && !config.office_enabled) { notice('Включите хотя бы один валидатор: PDF или OOXML.', true); return null; }
    if (config.office_enabled && !config.office_versions.length) { notice('Выберите хотя бы одну версию Office.', true); return null; }
    if (config.auth_method === 'password' && !config.password && !state.config.has_password) { notice('Введите пароль SSH.', true); field('password').focus(); return null; }
    if (config.auth_method === 'key' && !config.private_key.trim() && !state.config.has_private_key) { notice('Вставьте приватный ключ SSH.', true); field('private_key').focus(); return null; }
    if (pinChanged() && !$('pin-confirm').checked) { notice('Подтвердите независимую сверку отпечатка.', true); return null; }
    return config;
  }

  function renderStatus() {
    const status = state.status;
    $('run-state').textContent = !status ? 'Статус не загружен' : status.running ? 'Проверка выполняется' : 'Проверка не запущена';
    $('progress').replaceChildren();
    for (const [key, title] of [['scanned', 'Найдено'], ['queued', 'В очереди'], ['checked', 'Проверено']]) pair($('progress'), title, status?.[key] ?? '—');
    $('counts').replaceChildren();
    for (const [key, title] of Object.entries(labels)) pair($('counts'), title, status?.counts?.[key] ?? '—');
    $('run-meta').replaceChildren();
    pair($('run-meta'), 'Последний запуск', dateText(status?.last_started));
    pair($('run-meta'), 'Последнее завершение', dateText(status?.last_finished));
    $('last-error').hidden = !status?.last_error;
    $('last-error').textContent = status?.last_error ? `Последняя ошибка: ${status.last_error}` : '';
    $('worker').hidden = !status || status.worker_available === true;
    $('worker').textContent = status && !status.worker_available ? `Воркер недоступен. ${status.worker_error || 'Запуск проверки невозможен.'}` : '';
    $('sync').textContent = state.statusTime ? `Статус: ${dateText(state.statusTime)}` : 'Статус не загружен';
  }
  function updateFormats() {
    const select = $('format');
    const current = select.value;
    const formats = [...new Set(state.results.map((row) => String(row.format || '')).filter(Boolean))].sort();
    if (current && !formats.includes(current)) formats.push(current);
    select.replaceChildren(new Option('Все форматы', ''), ...formats.map((value) => new Option(value.toUpperCase(), value)));
    select.value = current;
  }
  function renderResults() {
    const query = $('search').value.trim().toLocaleLowerCase('ru-RU');
    const filtered = state.results.filter((row) =>
      (!query || `${row.name || ''} ${row.path || ''}`.toLocaleLowerCase('ru-RU').includes(query)) &&
      (!$('format').value || row.format === $('format').value) &&
      (!$('filter-status').value || row.status === $('filter-status').value));
    const pages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
    state.page = Math.min(state.page, pages - 1);
    $('result-count').textContent = state.resultsLoaded ? `${filtered.length} из ${state.results.length} файлов` : 'Результаты не загружены';
    $('results-sync').textContent = state.resultsTime ? `Обновлено: ${dateText(state.resultsTime)}` : '';
    const body = $('results-body'); body.replaceChildren();
    for (const row of filtered.slice(state.page * PAGE_SIZE, (state.page + 1) * PAGE_SIZE)) {
      const tr = el('tr');
      const name = el('td');
      const open = el('button', row.name || row.path || 'Без имени', 'v-file-button');
      open.type = 'button'; open.title = 'Подробности проверки';
      open.addEventListener('click', () => { state.detailId = row.id; renderDetails(row); $('details').showModal(); });
      name.append(open, el('span', row.path || '', 'v-path'));
      const status = el('td'); status.append(badge(row.status));
      const action = el('td');
      const retry = el('button', undefined, 'v-icon'); retry.type = 'button'; retry.dataset.retry = '';
      retry.title = 'Поставить на повторную проверку'; retry.setAttribute('aria-label', `Повторная проверка: ${row.name || row.path || row.id}`);
      const icon = el('img'); icon.src = '/icons/refresh-cw.svg'; icon.alt = ''; retry.append(icon);
      retry.addEventListener('click', () => runAction(async () => {
        await request('/retry', { method: 'POST', body: { id: row.id } });
        notice('Файл отмечен для повторной проверки.');
        await refresh();
      }));
      action.append(retry);
      tr.append(name, el('td', row.format || '—'), el('td', sizeText(row.size)), status, el('td', dateText(row.checked_at)), action);
      body.append(tr);
    }
    if (!filtered.length) {
      const row = el('tr');
      const cell = el('td', !state.resultsLoaded ? 'Результаты ещё не загружены.' : state.results.length ? 'Нет файлов по выбранным фильтрам.' : 'Результатов пока нет.', 'v-empty');
      cell.colSpan = 6; row.append(cell); body.append(row);
    }
    $('page').textContent = `${state.page + 1} / ${pages}`;
    $('prev').disabled = state.page === 0;
    $('next').disabled = state.page >= pages - 1;
    if ($('details').open) {
      const row = state.results.find((item) => item.id === state.detailId);
      if (row) renderDetails(row);
    }
    syncControls();
  }
  function renderDetails(row) {
    $('details-title').textContent = row.name || 'Результат проверки';
    const meta = $('detail-meta'); meta.replaceChildren();
    const source = row.source_status === 'not_checked' ? 'Не проверялся. Исходная валидность неизвестна.' : row.source_status === 'generator_pdfcpu_strict' ? 'Генератор: pdfcpu strict. Профиль не сопоставим с профилем воркера.' : row.source_status || 'Нет данных об исходной проверке';
    for (const [title, value] of [
      ['Путь', row.path], ['ID', row.id], ['Формат', row.format], ['Размер', sizeText(row.size)],
      ['Изменён', dateText(row.mtime)], ['Проверен', dateText(row.checked_at)], ['SHA256 файла', row.sha256],
      ['Текущий результат воркера', row.status === 'invalid' ? 'Невалиден по выбранному профилю. Это не означает, что файл повреждён.' : labels[row.status] || row.status], ['Исходная проверка', source],
      ['Задача генерации', row.source_task_id || 'Связь не установлена; журнал связывает только новые задачи.'],
    ]) pair(meta, title, value);
    const checks = $('detail-checks'); checks.replaceChildren();
    for (const check of Array.isArray(row.checks) ? row.checks : []) {
      const section = el('section', undefined, 'v-check-result');
      const head = el('div', undefined, 'v-section-head');
      head.append(el('h3', `${check.validator || 'Валидатор не указан'} · ${check.version || 'Версия не указана'}`), badge(check.status));
      section.append(head, el('p', `Профиль: ${check.profile || 'не указан'}`, 'v-muted'), el('p', check.details || 'Подробности отсутствуют.'));
      checks.append(section);
    }
    if (!checks.childElementCount) checks.append(el('p', 'Подробных результатов проверки пока нет.', 'v-muted'));
  }

  function markStale(message) {
    state.stale = true;
    $('stale').hidden = false;
    $('stale').textContent = `${message} Данные могут быть устаревшими. Последняя синхронизация статуса: ${dateText(state.statusTime)}; файлов: ${dateText(state.resultsTime)}.`;
    $('connection').textContent = 'Нет свежих данных';
  }
  function schedulePoll() {
    clearTimeout(state.pollTimer);
    if (state.authorized && !state.busy && !document.hidden && navigator.onLine) state.pollTimer = setTimeout(refresh, 5000);
  }
  function refresh() {
    if (!state.authorized || document.hidden) return Promise.resolve();
    if (state.pollPromise) return state.pollPromise;
    clearTimeout(state.pollTimer);
    const epoch = state.epoch;
    state.pollPromise = (async () => {
      let failed = false;
      let aborted = false;
      for (const path of ['/status', '/results']) {
        if (!state.authorized || epoch !== state.epoch) return;
        try {
          const data = await request(path, { scope: 'poll', timeout: 20000 });
          if (!state.authorized || epoch !== state.epoch) return;
          if (path === '/status') {
            if (!data || typeof data.running !== 'boolean') throw new APIError('Некорректный ответ статуса.');
            state.status = data; state.statusTime = new Date(); renderStatus();
          } else {
            if (!Array.isArray(data) || data.some((row) => !row || typeof row !== 'object')) throw new APIError('Некорректный ответ результатов.');
            state.results = data; state.resultsLoaded = true; state.resultsTime = new Date(); updateFormats(); renderResults();
          }
        } catch (error) {
          if (error.name === 'AbortError') { aborted = true; break; }
          if (!state.authorized || epoch !== state.epoch) return;
          failed = true; markStale(error.message);
        }
      }
      if (!failed && !aborted && epoch === state.epoch && state.authorized) {
        state.stale = false; $('stale').hidden = true; $('connection').textContent = 'Подключено';
      }
    })().finally(() => { state.pollPromise = null; syncControls(); schedulePoll(); });
    syncControls();
    return state.pollPromise;
  }
  async function runAction(action) {
    if (state.busy || !state.authorized) return;
    state.busy = true; syncControls(); notice('');
    stopPolling();
    try {
      if (state.pollPromise) await state.pollPromise;
      if (state.authorized) await action();
    }
    catch (error) {
      if (error.name !== 'AbortError' && state.authorized) {
        notice(error.status === 409 ? `Конфликт: ${error.message}` : error.message, true);
        if (!error.status) markStale(error.message);
        if (error.status === 409) await refresh();
      }
    } finally { state.busy = false; syncControls(); schedulePoll(); }
  }
  async function establishSession(token) {
    if (state.authBusy) return;
    state.authBusy = true;
    $('login-button').disabled = true; $('session-retry').disabled = true;
    $('auth-message').textContent = 'Проверка сессии…';
    try {
      await request('/session', token === undefined ? { scope: 'auth' } : { method: 'POST', body: { token }, scope: 'auth' });
      token = undefined;
      state.authorized = true; state.epoch += 1;
      $('token').value = '';
      $('auth').hidden = true; $('app').hidden = false; $('logout').hidden = false;
      $('connection').textContent = 'Загрузка…'; notice(''); renderStatus(); renderResults();
      state.busy = true; syncControls();
      try { await loadConfig(); } catch { /* Settings can be reloaded without ending the session. */ }
      state.busy = false; syncControls();
      await refresh();
    } catch (error) {
      if (error.name !== 'AbortError' && error.status !== 503) showAuth(error.status === 401 || error.status === 403 ? 'Требуется действующий токен администратора.' : error.message);
    } finally {
      token = undefined;
      $('token').value = '';
      state.authBusy = false; $('session-retry').disabled = false;
      if (!$('token').disabled) $('login-button').disabled = false;
    }
  }

  function selectTab(tab, focus = false) {
    if (!['overview', 'files', 'settings'].includes(tab)) tab = 'overview';
    state.tab = tab;
    for (const button of document.querySelectorAll('[data-tab]')) {
      const active = button.dataset.tab === tab;
      button.setAttribute('aria-selected', String(active)); button.tabIndex = active ? 0 : -1;
      $(`panel-${button.dataset.tab}`).hidden = !active;
      if (active && focus) button.focus();
    }
    try { localStorage.setItem('validation.tab', tab); } catch { /* Storage may be disabled. */ }
  }
  versions.forEach((version) => {
    const label = el('label', undefined, 'v-check');
    const input = el('input'); input.type = 'checkbox'; input.name = 'office_versions'; input.value = version;
    label.append(input, el('span', version === 'Microsoft365' ? 'Microsoft 365' : version.replace('Office', 'Office ')));
    $('office-versions').append(label);
  });
  Object.entries(labels).forEach(([value, label]) => $('filter-status').add(new Option(label, value)));
  for (const button of document.querySelectorAll('[data-tab]')) {
    button.addEventListener('click', () => selectTab(button.dataset.tab));
    button.addEventListener('keydown', (event) => {
      const tabs = ['overview', 'files', 'settings'];
      if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
      event.preventDefault();
      const index = event.key === 'Home' ? 0 : event.key === 'End' ? 2 : (tabs.indexOf(state.tab) + (event.key === 'ArrowRight' ? 1 : 2)) % 3;
      selectTab(tabs[index], true);
    });
  }
  form.addEventListener('input', (event) => {
    markDirty();
    if (['host', 'port', 'fingerprint'].includes(event.target.name)) {
      $('pin-confirm').checked = false; syncPin();
      if (event.target.name !== 'fingerprint') $('fingerprint-observed').hidden = true;
    }
    if (event.target !== $('office-all')) syncConditionalFields();
  });
  form.addEventListener('change', () => { markDirty(); syncConditionalFields(); });
  $('add-folder').addEventListener('click', () => { addFolder().focus(); markDirty(); });
  $('office-all').addEventListener('change', () => {
    document.querySelectorAll('[name="office_versions"]').forEach((input) => { input.checked = $('office-all').checked; });
    markDirty(); syncConditionalFields();
  });
  form.addEventListener('submit', (event) => {
    event.preventDefault();
    const config = serializeConfig();
    if (!config) return;
    runAction(async () => {
      try {
        await request('/config', { method: 'PUT', body: config });
        secretFields.forEach((name) => { field(name).value = ''; });
        state.dirty = false;
        // Re-read flags and normalized values; PUT is allowed to return an empty body.
        state.config = null;
        await loadConfig();
        $('test-result').hidden = true;
        notice('Настройки сохранены на сервере.');
      } finally { secretFields.forEach((name) => { config[name] = ''; }); }
    });
  });
  $('config-reload').addEventListener('click', () => {
    if (state.dirty && !window.confirm('Заменить несохранённые изменения сохранённым профилем?')) return;
    runAction(loadConfig);
  });
  $('fetch-fingerprint').addEventListener('click', () => {
    if (!field('host').reportValidity() || !field('port').reportValidity()) return;
    const host = field('host').value.trim(); const port = Number(field('port').value);
    runAction(async () => {
      $('fingerprint-observed').hidden = true;
      const data = await request('/fingerprint', { method: 'POST', body: { host, port } });
      if (!data?.fingerprint) throw new APIError('Сервер не вернул отпечаток.');
      $('fingerprint-observed').textContent = `${host}:${port} → ${data.fingerprint}`;
      $('fingerprint-observed').hidden = false;
      $('pin-confirm').checked = false;
      notice('Отпечаток получен, но не применён. После независимой сверки внесите его в поле SHA256 вручную.');
    });
  });
  $('test').addEventListener('click', () => runAction(async () => {
    $('test-result').hidden = true;
    const data = await request('/test', { method: 'POST', timeout: 60000 });
    if (!data || typeof data.ok !== 'boolean') throw new APIError('Некорректный ответ проверки подключения.');
    $('test-summary').textContent = `${data.ok ? 'Подключение успешно.' : 'Ошибка подключения.'}${data.error ? ` ${data.error}` : ''}${state.dirty ? ' Проверялся сохранённый профиль; изменения формы не использовались.' : ''}`;
    $('test-summary').classList.toggle('v-error', !data.ok);
    $('test-folders').replaceChildren();
    for (const folder of Array.isArray(data.folders) ? data.folders : []) $('test-folders').append(el('li', `${folder.path}: ${folder.ok ? 'доступна' : folder.error || 'недоступна'}`, folder.ok ? '' : 'v-error'));
    $('test-result').hidden = false;
  }));
  $('scan').addEventListener('click', () => runAction(async () => {
    await request('/scan', { method: 'POST' });
    notice(`Сканирование принято.${state.dirty ? ' Используется сохранённый профиль, без изменений формы.' : ''}`);
    await refresh();
  }));
  $('cancel').addEventListener('click', () => runAction(async () => {
    await request('/cancel', { method: 'POST' }); notice('Запрошена остановка. Ожидаем подтверждения сервера.'); await refresh();
  }));
  $('refresh').addEventListener('click', refresh);
  $('export').addEventListener('click', () => runAction(async () => {
    const blob = await request('/export', { blob: true, timeout: 60000 });
    const url = URL.createObjectURL(blob);
    const link = el('a'); link.href = url; link.download = `validation-${new Date().toISOString().slice(0, 10)}.csv`;
    document.body.append(link); link.click(); link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    notice('CSV всех результатов получен. Фильтры таблицы к экспорту не применяются.');
  }));
  for (const id of ['search', 'format', 'filter-status']) $(id).addEventListener(id === 'search' ? 'input' : 'change', () => { state.page = 0; renderResults(); });
  $('prev').addEventListener('click', () => { state.page -= 1; renderResults(); });
  $('next').addEventListener('click', () => { state.page += 1; renderResults(); });
  $('close-details').addEventListener('click', () => $('details').close());
  $('details').addEventListener('close', () => { state.detailId = null; });
  $('login').addEventListener('submit', (event) => { event.preventDefault(); const token = $('token').value; $('token').value = ''; establishSession(token); });
  $('session-retry').addEventListener('click', () => { $('token').disabled = false; establishSession(); });
  $('logout').addEventListener('click', () => runAction(async () => {
    await request('/session', { method: 'DELETE' });
    showAuth('Вы вышли из системы.');
  }));
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) { stopPolling(); if (state.authorized) markStale('Автообновление приостановлено в скрытой вкладке.'); }
    else refresh();
  });
  window.addEventListener('offline', () => { stopPolling(); if (state.authorized) { markStale('Браузер не подключён к сети.'); syncControls(); } });
  window.addEventListener('online', refresh);
  window.addEventListener('beforeunload', (event) => { if (state.dirty) { event.preventDefault(); event.returnValue = ''; } });
  window.addEventListener('pagehide', () => { stopPolling(); abortScope(); clearSecrets(); });
  window.addEventListener('pageshow', (event) => { if (event.persisted) establishSession(); });
  try { state.tab = localStorage.getItem('validation.tab') || 'overview'; } catch { /* Storage is optional. */ }
  selectTab(state.tab);
  establishSession();
})();

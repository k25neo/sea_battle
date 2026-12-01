'use strict';

const SIZE = 10;
const SIZES = [4, 3, 3, 2, 2, 2, 1, 1, 1, 1];
const LETTERS = 'АБВГДЕЖЗИК';
const SS_KEY = '***'; // сессия: переживает перезагрузку вкладки

let ws = null;
let connectTimer = 0;
let side = -1;
let oppName = '';
let myTurn = false;
let phase = 'menu'; // menu | placement | battle

// Сессия игрока {token, code} — по ней сервер пускает обратно в комнату
// после обрыва (телефон рвёт WebSocket, когда браузер сворачивают).
let session = null;
try { session = JSON.parse(sessionStorage.getItem(SS_KEY) || 'null'); } catch (e) {}

function saveSession(s) {
  session = s;
  if (s) sessionStorage.setItem(SS_KEY, JSON.stringify(s));
  else sessionStorage.removeItem(SS_KEY);
}

// Личность игрока для профилей и рейтинга: VK ID в кадре ВК, Telegram user
// id в Mini App, иначе постоянный «гостевой» id в localStorage
// (тот же браузер = тот же игрок).
const GUEST_KEY = '***';
let vkUserID = 0;
let tgUserID = 0;
let platformUserName = ''; // имя из Telegram/VK, если узнали
function guestID() {
  try {
    let g = localStorage.getItem(GUEST_KEY);
    if (!g) {
      g = crypto.randomUUID ? crypto.randomUUID()
        : 'x' + Date.now().toString(36) + Math.random().toString(36).slice(2, 10);
      localStorage.setItem(GUEST_KEY, g);
    }
    return g;
  } catch (e) { return ''; }
}
// playerName — как представить игрока: имя из Telegram/VK (если зашли через
// эти приложения), иначе введённое в поле, иначе нейтральное «Игрок».
function playerName() {
  return platformUserName || ($('name-input').value.trim()) || 'Игрок';
}
function ident() {
  return {
    vkId: vkUserID || 0,
    tgId: tgUserID || 0,
    tgInit: inTG && tgApp() ? tgApp().initData || '' : '', // подпись для проверки сервером
    guestId: guestID(),
  };
}
function profileID() {
  return vkUserID ? 'vk:' + vkUserID
    : tgUserID ? 'tg:' + tgUserID
    : (guestID() ? 'g:' + guestID() : '');
}

let reconnectAttempts = 0;
let reconnectTimer = null;
let rejoinPending = false;
const MAX_RECONNECTS = 40;

function stopReconnect() {
  clearTimeout(reconnectTimer);
  reconnectTimer = null;
  reconnectAttempts = 0;
}

// --- Расстановка ---
let ships = [];        // [{sizeIdx, cells}]
let horizontal = true;
let fleetSent = false;
let quickMatch = false; // вход по «Найти бой» (публичная комната)

// --- Бой ---
let myMarks = {};      // 'x,y' -> miss|hit|sunk|area — выстрелы по мне
let enemyMarks = {};   // 'x,y' -> miss|hit|sunk|area — мои выстрелы

const $ = (id) => document.getElementById(id);
const key = (x, y) => x + ',' + y;

// Вход по ссылке вида …?room=КОД — гость играет без ручного ввода кода.
const inviteCode = (function () {
  const p = new URLSearchParams(location.search).get('room');
  if (p) history.replaceState(null, '', location.pathname); // неjoining на reload
  return p ? p.trim().toUpperCase() : null;
})();
let joinViaLink = false;

// ---------- Построение полей ----------

function buildBoard(container, clickable) {
  container.innerHTML = '';
  for (let y = 0; y <= SIZE; y++) {
    for (let x = 0; x <= SIZE; x++) {
      const d = document.createElement('div');
      if (x === 0 && y === 0) {
        d.className = 'corner';
      } else if (y === 0) {
        d.className = 'label';
        d.textContent = LETTERS[x - 1];
      } else if (x === 0) {
        d.className = 'label';
        d.textContent = y;
      } else {
        d.className = 'cell';
        d.dataset.x = x - 1;
        d.dataset.y = y - 1;
      }
      container.appendChild(d);
    }
  }
  if (clickable) {
    container.onclick = (e) => {
      const c = e.target.closest('.cell');
      if (c) onEnemyClick(+c.dataset.x, +c.dataset.y);
    };
  }
}

function cellOf(container, x, y) {
  return container.querySelector(`.cell[data-x="${x}"][data-y="${y}"]`);
}

// ---------- Расстановка ----------

function nextSizeIdx() {
  const used = SIZES.map(() => 0);
  for (const s of ships) used[s.sizeIdx]++;
  return used.findIndex((n, i) => n < 1);
}

function shipCells(x, y, size) {
  const cells = [];
  for (let i = 0; i < size; i++) {
    const c = { x: horizontal ? x + i : x, y: horizontal ? y : y + i };
    if (c.x >= SIZE || c.y >= SIZE) return null;
    cells.push(c);
  }
  return cells;
}

function isNear(cx, cy, x, y) {
  return Math.abs(cx - x) <= 1 && Math.abs(cy - y) <= 1;
}

function canPlace(cells, excludeShip) {
  for (const s of ships) {
    if (s === excludeShip) continue;
    for (const sc of s.cells) {
      for (const c of cells) {
        if (isNear(sc.x, sc.y, c.x, c.y)) return false;
      }
    }
  }
  return true;
}

function renderPlaceBoard() {
  const b = $('place-board');
  b.querySelectorAll('.cell').forEach((c) => (c.className = 'cell'));
  const idx = nextSizeIdx();
  for (const s of ships) {
    for (const c of s.cells) {
      cellOf(b, c.x, c.y).classList.add('ship');
    }
  }
  $('fleet-left').innerHTML = SIZES
    .map((n, i) => `<div class="fship ${i === idx ? 'next' : ''} ${i < idx ? 'done' : ''}">` +
      '<i></i>'.repeat(n) + '</div>')
    .join('');
  $('btn-ready').disabled = !(ships.length === SIZES.length) || fleetSent;
}

function preview(cells, ok) {
  const b = $('place-board');
  clearPreview();
  if (!cells) return;
  previewCells = cells;
  for (const c of cells) {
    const el = cellOf(b, c.x, c.y);
    if (el) el.classList.add(ok ? 'preview' : 'preview-bad');
  }
}

let previewCells = [];
function clearPreview() {
  const b = $('place-board');
  for (const c of previewCells) {
    const el = cellOf(b, c.x, c.y);
    if (el) el.classList.remove('preview', 'preview-bad');
  }
  previewCells = [];
}

function setupPlacement() {
  const b = $('place-board');
  buildBoard(b, false);
  b.addEventListener('click', (e) => {
    const c = e.target.closest('.cell');
    if (!c || fleetSent) return;
    const x = +c.dataset.x, y = +c.dataset.y;
    // Клик по уже поставленному кораблю — убрать его.
    const existing = ships.find((s) => s.cells.some((sc) => sc.x === x && sc.y === y));
    if (existing) {
      ships = ships.filter((s) => s !== existing);
      renderPlaceBoard();
      return;
    }
    const idx = nextSizeIdx();
    if (idx === -1) return;
    const cells = shipCells(x, y, SIZES[idx]);
    if (!cells || !canPlace(cells)) {
      flashToast('Здесь нельзя поставить корабль');
      return;
    }
    ships.push({ sizeIdx: idx, cells });
    clearPreview();
    renderPlaceBoard();
  });
  b.addEventListener('mousemove', (e) => {
    const c = e.target.closest('.cell');
    if (!c || fleetSent) { clearPreview(); return; }
    const x = +c.dataset.x, y = +c.dataset.y;
    const idx = nextSizeIdx();
    if (idx === -1) { clearPreview(); return; }
    const cells = shipCells(x, y, SIZES[idx]);
    if (!cells || !canPlace(cells)) {
      preview(cells, false);
    } else {
      preview(cells, true);
    }
  });
  b.addEventListener('mouseleave', clearPreview);
}

function randomFleet() {
  ships = [];
  for (let idx = 0; idx < SIZES.length; idx++) {
    for (let tries = 0; tries < 300; tries++) {
      horizontal = Math.random() < 0.5;
      const x = Math.floor(Math.random() * (horizontal ? SIZE - SIZES[idx] + 1 : SIZE));
      const y = Math.floor(Math.random() * (horizontal ? SIZE : SIZE - SIZES[idx] + 1));
      const cells = shipCells(x, y, SIZES[idx]);
      if (cells && canPlace(cells)) {
        ships.push({ sizeIdx: idx, cells });
        break;
      }
    }
  }
  renderPlaceBoard();
}

// ---------- Бой ----------

function appendChat(name, text, own) {
  const box = $('chat-box');
  const row = document.createElement('div');
  row.className = 'chat-line' + (own ? ' own' : '');
  const n = document.createElement('b');
  n.textContent = name + ': ';
  const t = document.createElement('span');
  t.textContent = text; // textContent — никакой вставки HTML
  row.appendChild(n);
  row.appendChild(t);
  box.appendChild(row);
  box.scrollTop = box.scrollHeight;
}

function sendChat() {
  const inp = $('chat-input');
  const text = inp.value.trim();
  if (!text || !ws || ws.readyState !== WebSocket.OPEN) return;
  ws.send(JSON.stringify({ type: 'chat', text }));
  inp.value = '';
  inp.focus();
}

function onEnemyClick(x, y) {
  if (phase !== 'battle' || !myTurn) return;
  if (enemyMarks[key(x, y)]) return;
  ws.send(JSON.stringify({ type: 'fire', x, y }));
  myTurn = false; // до ответа сервера клики запрещены
}

function applyMarks(container, marks) {
  for (const [k, v] of Object.entries(marks)) {
    const [x, y] = k.split(',').map(Number);
    const el = cellOf(container, x, y);
    if (el) el.classList.add(v);
  }
}

function renderBoards() {
  const my = $('my-board'), en = $('enemy-board');
  my.querySelectorAll('.cell').forEach((c) => (c.className = 'cell'));
  en.querySelectorAll('.cell').forEach((c) => (c.className = 'cell'));
  for (const s of ships) {
    for (const c of s.cells) cellOf(my, c.x, c.y).classList.add('ship');
  }
  applyMarks(my, myMarks);
  applyMarks(en, enemyMarks);
}

function markShot(marks, msg) {
  if (msg.sunk) {
    for (const c of msg.cells) marks[key(c.x, c.y)] = 'sunk';
    for (const c of msg.area) {
      const k = key(c.x, c.y);
      if (!marks[k]) marks[k] = 'area';
    }
  } else {
    marks[key(msg.x, msg.y)] = msg.hit ? 'hit' : 'miss';
  }
}

// ---------- Статус боя и часы хода ----------

const TURN_SECONDS = 30; // совпадает с turnTime на сервере

let statusBase = '';
let turnDeadline = 0; // 0 — часы не тикают

function setStatus(text) {
  statusBase = text;
  turnDeadline = 0;
  renderStatus();
}

function setTurnClock() { // вызвать после смены myTurn
  turnDeadline = myTurn && phase === 'battle'
    ? Date.now() + TURN_SECONDS * 1000 : 0;
  renderStatus();
}

function renderStatus() {
  let t = statusBase;
  if (turnDeadline && myTurn && phase === 'battle') {
    const left = Math.ceil((turnDeadline - Date.now()) / 1000);
    if (left > 0) t += ` · ⏳ ${left} с`;
  }
  $('battle-status').textContent = t;
  // На телефоне статус можно не увидеть (скролл): пусть светится поле,
  // по которому стрелять, а чужое ходом приглушается.
  const hot = myTurn && phase === 'battle';
  document.body.classList.toggle('my-turn', hot);
  $('enemy-board').classList.toggle('hot', hot);
}

setInterval(renderStatus, 500);

// Тактильный отклик: попадание, гибель корабля, финал.
function buzz(pattern) {
  try { if (navigator.vibrate) navigator.vibrate(pattern); } catch (e) {}
}

function setPlacementStatus(text) {
  $('placement-status').textContent = text;
}

function showOpponent(name) {
  oppName = name || '';
  $('opp-name-own').textContent = ''; // на своём поле имя соперника не к месту
  $('opp-name-enemy').textContent = oppName ? `(${oppName})` : '';
}

// ---------- Сообщения сервера ----------

function handleMessage(msg) {
  switch (msg.type) {
    case 'room':
      side = msg.side;
      rejoinPending = false;
      stopReconnect();
      saveSession({ token: msg.token, code: msg.code });
      $('room-code').textContent = msg.code;
      // Ссылка-приглашение для соперника.
      $('invite-link').value = location.origin + location.pathname + '?room=' + msg.code;
        // Мост может быть подложен как vk-bridge.min.js, так и хостом ВК.
      if (navigator.share || bridge() || inTG) $('btn-share').classList.remove('hidden');
      if (inTG) { // в Telegram вызов соперника — через чат, подскажем как
        $('tg-hint').textContent = 'Вызов в чате: набери @SeaBattle74Bot ' + msg.code;
        $('tg-hint').classList.remove('hidden');
      }
      if (phase !== 'battle') {
        phase = 'placement';
        fleetSent = false;
        ships = [];
        myMarks = {};
        enemyMarks = {};
        showOpponent('');
        $('chat-box').innerHTML = '';
        $('open-rooms').classList.add('hidden');
        setPlacementStatus(quickMatch ? 'Ищем соперника…' : 'Ожидание второго игрока…');
        showScreen('placement');
        renderPlaceBoard();
      }
      break;

    case 'rooms':
      if (phase === 'placement' && oppName === '') renderOpenRooms(msg.open);
      break;

    case 'opponent':
      showOpponent(msg.name);
      $('open-rooms').classList.add('hidden');
      if (phase === 'placement' && !fleetSent) {
        setPlacementStatus(`${msg.name} в сети — расставьте корабли`);
      }
      break;

    case 'placed':
      setPlacementStatus('Флот готов, ждём соперника…');
      break;

    case 'snapshot':
      applySnapshot(msg);
      break;

    case 'start':
      if (phase !== 'battle') {
        phase = 'battle';
        myMarks = {};
        enemyMarks = {};
        $('chat-box').innerHTML = '';
        buildBoard($('my-board'), false);
        buildBoard($('enemy-board'), true);
        showScreen('battle');
      }
      myTurn = msg.youTurn;
      setStatus(myTurn ? 'Ваш ход — стреляйте по полю противника' : `Ход ${oppName || 'соперника'}…`);
      setTurnClock();
      renderBoards();
      vk("VKWebAppInterceptorsStart"); // бой идёт — закрывать только с подтверждением
      break;

    case 'timeout':
      myTurn = msg.youTurn;
      setStatus(myTurn ? 'Время вышло — соперник ждёт, стреляйте!'
                       : `Ход ${oppName || 'соперника'}…`);
      setTurnClock();
      flashToast(myTurn ? 'Соперник замолчал — ход ваш' : 'Ваш ход истёк по времени');
      buzz(myTurn ? 60 : [80, 60, 80]);
      break;

    case 'shot': {
      const myShot = msg.target === 'enemy';
      markShot(myShot ? enemyMarks : myMarks, msg);
      renderBoards();
      if (myShot) {
        setStatus(msg.hit ? 'Попадание! Стреляйте ещё' : 'Мимо…');
        buzz(msg.sunk ? [90, 50, 90] : msg.hit ? 45 : 12);
      } else if (msg.hit) {
        buzz([130, 70, 130]); // по нам попали
      }
      break;
    }

    case 'chat':
      appendChat(msg.name, msg.text, msg.own);
      break;

    case 'opponent_off':
      flashToast('Связь с соперником оборвалась, ждём возврата…');
      if (phase === 'placement') setPlacementStatus('Соперник отключился, ждём…');
      if (phase === 'battle') { setStatus('Соперник отключился, ждём до 5 минут…'); setTurnClock(); }
      break;

    case 'opponent_back':
      flashToast('Соперник снова в сети');
      if (phase === 'battle') { setStatus(myTurn ? 'Ваш ход' : `Ход ${oppName || 'соперника'}…`); setTurnClock(); }
      break;

    case 'game_over':
      phase = 'menu';
      turnDeadline = 0;
      vk("VKWebAppInterceptorsStop");
      stopReconnect();
      saveSession(null);
      let overText = msg.youWon ? 'Весь флот противника потоплен.' : 'Ваш флот уничтожен.';
      if (typeof msg.elo === 'number' && msg.elo > 0) {
        overText += ' Рейтинг: ' + msg.elo +
          (msg.eloDelta ? (msg.eloDelta > 0 ? ' (+' + msg.eloDelta + ')' : ' (' + msg.eloDelta + ')') : '') + '.';
      }
      showOverlay(msg.youWon ? '🏆 Победа!' : '💥 Поражение',
        overText,
        ws && ws.readyState === WebSocket.OPEN); // комната жива ещё пару минут — можно реванш
      buzz(msg.youWon ? 300 : [100, 80, 100, 80, 250]);
      break;

    case 'rematch':
      phase = 'placement';
      fleetSent = false;
      ships = [];
      myMarks = {};
      enemyMarks = {};
      turnDeadline = 0;
      $('chat-box').innerHTML = '';
      $('overlay').classList.add('hidden');
      $('btn-rematch').disabled = false;
      renderPlaceBoard();
      setPlacementStatus('Реванш! Расставьте корабли');
      $('open-rooms').classList.add('hidden');
      showScreen('placement');
      break;

    case 'opponent_left':
      phase = 'menu';
      vk("VKWebAppInterceptorsStop");
      stopReconnect();
      saveSession(null);
      showOverlay('Соперник отключился', 'Игра прервана.');
      break;

    case 'replaced':
      // Тот же бой открыли ещё раз — старое окно уступает дорогу новому.
      giveUp('Игра открыта в другом окне',
             'Эта вкладка передала управление новой. Если это были вы — просто играйте там.');
      break;

    case 'pending':
      // Ответ на «для меня есть вызов?»: есть код — идём в комнату.
      if (phase === 'menu' && msg.code) {
        joinViaLink = true;
        leaveToJoin(msg.code);
      }
      break;

    case 'error':
      if (rejoinPending) {
        rejoinPending = false;
        sessionGone();
        break;
      }
      if (joinViaLink) {
        joinViaLink = false;
        showScreen('menu');
        flashToast(msg.message + ' — попросите у друга новую ссылку');
        break;
      }
      flashToast(msg.message);
      if (msg.message === 'сейчас не ваш ход') {
        myTurn = false;
      }
      break;
  }
}

// Восстановление состояния после переподключения.
function applySnapshot(msg) {
  showOpponent(msg.opponent);
  if (msg.phase === 'finished') {
    phase = 'menu';
    stopReconnect();
    saveSession(null);
    showOverlay('Игра завершена', 'Пока вы были offline, партия закончилась.');
    return;
  }
  if (msg.phase === 'playing') {
    // Восстанавливаем свои корабли (sizeIdx подбираем по длине).
    const rebuilt = [];
    for (const cells of msg.fleet || []) {
      const idx = SIZES.findIndex(
        (n, i) => n === cells.length && !rebuilt.some((s) => s.sizeIdx === i));
      rebuilt.push({ sizeIdx: idx === -1 ? 0 : idx, cells });
    }
    ships = rebuilt;
    myMarks = marksToObj(msg.board);
    mergeArea(myMarks, msg.area);
    enemyMarks = marksToObj(msg.enemy);
    mergeArea(enemyMarks, msg.enemyArea);
    myTurn = msg.youTurn;
    phase = 'battle';
    $('chat-box').innerHTML = ''; // историю пришлют следом отдельными chat
    buildBoard($('my-board'), false);
    buildBoard($('enemy-board'), true);
    showScreen('battle');
    renderBoards();
    setStatus(myTurn ? 'Ваш ход — стреляйте по полю противника' : `Ход ${oppName || 'соперника'}…`);
    setTurnClock();
    return;
  }
  // waiting | placing
  phase = 'placement';
  fleetSent = !!msg.ready;
  if (msg.fleet && msg.fleet.length) {
    const rebuilt = [];
    for (const cells of msg.fleet) {
      const idx = SIZES.findIndex(
        (n, i) => n === cells.length && !rebuilt.some((s) => s.sizeIdx === i));
      rebuilt.push({ sizeIdx: idx === -1 ? 0 : idx, cells });
    }
    ships = rebuilt;
  }
  showScreen('placement');
  renderPlaceBoard();
  if (fleetSent) setPlacementStatus('Флот готов, ждём соперника…');
  else setPlacementStatus(msg.opponent ? `${msg.opponent} в сети — расставьте корабли` : 'Ожидание второго игрока…');
}

function marksToObj(marks) {
  const o = {};
  for (const m of marks || []) {
    o[key(m.x, m.y)] = m.sunk ? 'sunk' : m.hit ? 'hit' : 'miss';
  }
  return o;
}

function mergeArea(marks, area) {
  for (const c of area || []) {
    const k = key(c.x, c.y);
    if (!marks[k]) marks[k] = 'area';
  }
}

// ---------- Сеть ----------

function connect(sendObj) {
  rejoinPending = sendObj.type === 'rejoin';
  if (ws) {
    try { ws.close(); } catch (e) {}
  }
  // URL эндпоинта берём относительно адреса страницы,
  // чтобы работало и в корне, и под префиксом /sea/.
  const u = new URL('ws', location.href);
  u.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
  ws = new WebSocket(u.href);
  // Watchdog: браузер Telegram (особенно десктопный) умеет «тихо» не
  // поднимать WebSocket — не даём игроку вечно смотреть на крутилку.
  clearTimeout(connectTimer);
  connectTimer = setTimeout(() => {
    if (ws && ws.readyState === WebSocket.CONNECTING) {
      giveUp('Нет связи с сервером',
        'Браузер не может установить соединение с игровым сервером. ' +
        'Перезагрузите страницу или откройте игру в обычном браузере.');
    }
  }, 8000);
  ws.onopen = () => {
    clearTimeout(connectTimer);
    // Вход в комнату — заодно паспорт: по нему сервер ведёт профиль.
    if (sendObj.type === 'create' || sendObj.type === 'join' ||
        sendObj.type === 'find' || sendObj.type === 'pending') {
      Object.assign(sendObj, ident());
    }
    ws.send(JSON.stringify(sendObj));
  };
  ws.onmessage = (e) => {
    try { handleMessage(JSON.parse(e.data)); } catch (err) {}
  };
  ws.onclose = () => {
    if (phase === 'menu' && !session) return;
    if (session && session.token && reconnectAttempts < MAX_RECONNECTS) {
      scheduleReconnect();
    } else if (phase !== 'menu') {
      giveUp('Соединение потеряно', 'Не удалось переподключиться. Начните новую игру.');
    }
  };
}

function scheduleReconnect() {
  const delay = Math.min(1000 * Math.pow(1.6, reconnectAttempts), 8000);
  reconnectAttempts++;
  if (reconnectAttempts === 1) flashToast('Связь потеряна — переподключение…');
  clearTimeout(reconnectTimer);
  reconnectTimer = setTimeout(() => {
    if (!session || !session.token) return;
    connect({ type: 'rejoin', token: session.token });
  }, delay);
}

function giveUp(title, text) {
  phase = 'menu';
  stopReconnect();
  saveSession(null);
  showOverlay(title, text);
}

// Сервер отказал в переподключении (комната удалена/игра закончилась).
function sessionGone() {
  giveUp('Игра не найдена', 'Сессия истекла — начните новую игру.');
}

// ---------- Экраны и прочее ----------

function showScreen(name) {
  document.body.dataset.screen = name; // фон за экраном следит за переключением
  for (const s of ['menu', 'placement', 'battle', 'leaders']) {
    $('screen-' + s).classList.toggle('hidden', s !== name);
  }
}

function showOverlay(title, text, withRematch) {
  $('overlay-title').textContent = title;
  $('overlay-text').textContent = text;
  $('btn-rematch').classList.toggle('hidden', !withRematch);
  $('btn-again').classList.toggle('primary', !withRematch);
  $('overlay').classList.remove('hidden');
}

let toastTimer = null;
function flashToast(text) {
  const t = $('toast');
  t.textContent = text;
  t.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.add('hidden'), 2500);
}

// ---------- Кнопки ----------

$('btn-copy').onclick = async () => {
  const link = $('invite-link').value;
  try {
    await navigator.clipboard.writeText(link);
    flashToast('Ссылка скопирована');
  } catch (e) {
    // fallback для старых браузеров
    const el = $('invite-link');
    el.select();
    document.execCommand('copy');
    flashToast('Ссылка скопирована');
  }
};

$('btn-share').onclick = async () => {
  const link = $('invite-link').value;
  const code = (session && session.code) || $('room-code').textContent;
  if (inTG) {
    // В Telegram нет системного шаринга — открываем окно «Переслать…»
    const app = tgApp();
    app.openTelegramLink('https://t.me/share/url?url=' + encodeURIComponent(link) +
      '&text=' + encodeURIComponent('Морской бой, код комнаты ' + code + '. Заходи:'));
    return;
  }
  if (inVK) {
    vk("VKWebAppShare", { link }); // системный шаринг внутри ВК
    return;
  }
  if (navigator.share) {
    navigator.share({
      title: 'Морской бой',
      text: `Заходи в бой, код комнаты ${code}:`,
      url: link,
    }).catch(() => {});
    return;
  }
  $('btn-copy').click();
};

$('btn-find').onclick = () => {
  const name = playerName();
  quickMatch = true;
  connect({ type: 'find', name });
};

$('btn-rotate').onclick = () => {
  horizontal = !horizontal;
  renderPlaceBoard();
};

$('btn-random').onclick = () => {
  if (!fleetSent) randomFleet();
};

$('btn-clear').onclick = () => {
  if (!fleetSent) {
    ships = [];
    renderPlaceBoard();
  }
};

$('btn-ready').onclick = () => {
  if (ships.length !== SIZES.length || fleetSent) return;
  ws.send(JSON.stringify({
    type: 'place',
    fleet: ships.map((s) => s.cells),
  }));
  fleetSent = true;
  renderPlaceBoard();
  setPlacementStatus('Флот готов, ждём соперника…');
};

$('btn-again').onclick = () => {
  saveSession(null);
  location.reload();
};

$('btn-rematch').onclick = () => {
  if (!ws || ws.readyState !== WebSocket.OPEN) return;
  $('btn-rematch').disabled = true;
  ws.send(JSON.stringify({ type: 'rematch' }));
};

// ---------- Таблица лидеров ----------

$('btn-leaders').onclick = () => {
  showScreen('leaders');
  loadLeaders();
};
$('btn-leaders-back').onclick = () => showScreen('menu');

async function loadLeaders() {
  const el = $('leaders-list');
  el.textContent = 'Загружаем…';
  let d = null;
  try {
    const url = new URL('api/leaders?limit=20&me=' + encodeURIComponent(profileID()), location.href).href;
    d = await (await fetch(url)).json();
  } catch (e) {}
  el.innerHTML = '';
  const rows = (d && d.leaders) || [];
  const medals = ['🥇', '🥈', '🥉'];
  for (const p of rows) {
    const div = document.createElement('div');
    div.className = 'leader-row';
    div.textContent = `${medals[p.rank - 1] || p.rank + '.'} ${p.name} — ${p.elo}` +
      ` · ${p.wins}/${p.games}`;
    el.appendChild(div);
  }
  if (!rows.length && !(d && d.me)) {
    el.textContent = 'Топ пустой: в него попадают после 3 сыгранных партий. Самое время!';
    return;
  }
  const me = document.createElement('div');
  me.className = 'leader-row me';
  if (d && d.me) {
    me.textContent = d.me.rank
      ? `Ты: ${d.me.elo} · ${d.me.wins}/${d.me.games} · ${d.me.rank}-е место`
      : `Твой рейтинг: ${d.me.elo} · сыграно ${d.me.games}. Место даётся после 3 партий.`;
  } else {
    me.textContent = 'Сыграй партию — профиль появится в таблице.';
  }
  el.appendChild(me);
}

$('btn-send').onclick = sendChat;
$('chat-input').addEventListener('keydown', (e) => {
  if (e.key === 'Enter') {
    e.preventDefault();
    sendChat();
  }
});

document.addEventListener('keydown', (e) => {
  if (phase === 'placement' && !fleetSent &&
      (e.key === 'r' || e.key === 'R' || e.key === 'к' || e.key === 'К')) {
    horizontal = !horizontal;
    renderPlaceBoard();
  }
});

// ---------- Открытые комнаты (быстрый подбор) ----------

function renderOpenRooms(list) {
  const box = $('open-rooms'), inner = $('open-rooms-list');
  if (phase !== 'placement') { box.classList.add('hidden'); return; }
  box.classList.remove('hidden');
  inner.innerHTML = '';
  if (!list || !list.length) {
    const d = document.createElement('div');
    d.className = 'or-empty';
    d.textContent = 'Пока никто не ждёт — ждите здесь, соперник появится в этом списке.';
    inner.appendChild(d);
    return;
  }
  for (const r of list) {
    const b = document.createElement('button');
    b.textContent = `${r.code} · ${r.host}`;
    b.onclick = () => leaveToJoin(r.code);
    inner.appendChild(b);
  }
}

// Уходим из своей комнаты в чужую (свой слот просто истечёт по таймауту).
function leaveToJoin(code) {
  stopReconnect();
  saveSession(null);
  phase = 'menu'; // чтобы onclose старого соединения ничего не показал
  if (ws) {
    try { ws.close(); } catch (e) {}
  }
  quickMatch = false;
  connect({ type: 'join', code, name: playerName() });
}

// ---------- Открытые комнаты на главной ----------

async function loadMenuRooms() {
  const box = $('menu-rooms');
  try {
    const resp = await fetch(new URL('api/rooms', location.href).href);
    var rooms = await resp.json();
  } catch (e) {
    rooms = [];
  }
  if (phase !== 'menu' || !Array.isArray(rooms) || !rooms.length) {
    box.classList.add('hidden');
    return;
  }
  box.classList.remove('hidden');
  const inner = $('menu-rooms-list');
  inner.innerHTML = '';
  for (const r of rooms) {
    const b = document.createElement('button');
    b.textContent = `${r.code} · ${r.host}`;
    b.onclick = () => {
      quickMatch = false;
      connect({ type: 'join', code: r.code, name: playerName() });
    };
    inner.appendChild(b);
  }
}

// ---------- VK Mini Apps ----------
// Игра работает и вне ВК: если мост не отозвался — просто игнорируем.

let inVK = false;

// Официальная сборка @vkontakte/vk-bridge даёт window.vkBridge;
// исторически хост ВК подкладывал window.VKBridge — поддерживаем оба.
function bridge() {
  const b = window.vkBridge || window.VKBridge;
  return b && typeof b.send === 'function' ? b : null;
}

function vk(feature, params) {
  return new Promise((resolve) => {
    try {
      const b = bridge();
      if (b) {
        b.send(feature, params || {})
          .then(resolve)
          .catch(() => resolve(null));
      } else {
        resolve(null);
      }
    } catch (e) {
      resolve(null);
    }
  });
}

async function initVK() {
  const hasBridge = !!bridge();
  const ok = await vk("VKWebAppInit");
  // Телеметрия состояния моста: сервер пишет запрос в access-лог.
  try {
    fetch(new URL('api/vkstat', location.href).href +
          '?bridge=' + (hasBridge ? 1 : 0) + '&init=' + (ok ? 1 : 0) +
          '&failed=' + (window.__vkScriptFailed ? 1 : 0));
  } catch (e) {}
  if (!ok) return false;
  inVK = true;
  vk("VKWebAppSetViewSettings", {
    status_bar_style: "dark",
    action_bar_color: "#0b1626",
    navigation_bar_color: "#0b1626",
  });
  vk("VKWebAppDisableSwipeBack"); // назад свайпом — не из боя
  const me = await vk("VKWebAppGetUserInfo");
  if (me && me.id) vkUserID = me.id; // профиль и рейтинг привязываются к VK ID
  try {
    fetch(new URL('api/vkstat', location.href).href +
          '?user=' + encodeURIComponent(me && me.first_name || 'null'));
  } catch (e) {}
  if (me && me.first_name) {
    platformUserName = [me.first_name, me.last_name].filter(Boolean).join(' ').trim();
    if (!$("name-input").value) $("name-input").value = me.first_name;
  }
  return true;
}

// ---------- Telegram Mini Apps ----------
// Вне Telegram скрипт telegram-web-app.js безвреден: window.Telegram.WebApp
// есть только внутри клиентского WebView, иначе просто играем как в браузере.

let inTG = false;
let startParamRoom = ''; // код комнаты из deep-ссылки t.me/bot?startapp=КОД

function tgApp() {
  const a = window.Telegram && window.Telegram.WebApp;
  return a && a.initDataUnsafe ? a : null;
}

// initDataUnsafe доступен синхронно сразу после загрузки скрипта — важно
// вызвать до первого connect(), чтобы tgId попал в create/join-сообщение.
function initTG() {
  const app = tgApp();
  if (!app) return false;
  inTG = true;
  try { app.ready(); app.expand(); } catch (e) {}
  try {
    app.setHeaderColor && app.setHeaderColor('#0b1626');
    app.setBackgroundColor && app.setBackgroundColor('#0b1626');
  } catch (e) {}
  const user = app.initDataUnsafe.user;
  if (user && user.id) tgUserID = user.id; // профиль и рейтинг — за tg id
  const name = user && [user.first_name, user.last_name].filter(Boolean).join(' ').trim()
    || (user && user.username);
  if (name) platformUserName = name;
  if (name && !$('name-input').value) $('name-input').value = name;
  const sp = String(app.initDataUnsafe.start_param || '')
    .toUpperCase().replace(/[^A-Z0-9]/g, '');
  if (sp.length === 5) startParamRoom = sp; // 5 букв — формат кода комнаты
  return true;
}

// ---------- Статистика сервера ----------

async function loadStats() {
  try {
    const resp = await fetch(new URL('api/stats', location.href).href);
    const s = await resp.json();
    const parts = [`👥 ${s.playersOnline} в сети`, `⚔️ боёв сейчас: ${s.playing}`];
    if (s.gamesFinished > 0) parts.push(`сыграно партий: ${s.gamesFinished}`);
    $('stats-line').textContent = parts.join(' · ');
  } catch (e) {
    $('stats-line').textContent = '';
  }
}

// ---------- Старт ----------

setupPlacement();
buildBoard($('my-board'), false);
buildBoard($('enemy-board'), true);
showScreen('menu');

// Если вкладка пережила перезагрузку (телефон «выбросил» страницу) —
// сразу пробуем вернуться в комнату. Если открыта ссылка-приглашение или
// deep-ссылка бота (?startapp=КОД) — гость входит автоматически.
initTG(); // синхронно: tgId и startparam нужны до первого connect
if (session && session.token) {
  connect({ type: 'rejoin', token: session.token });
} else if (inviteCode) {
  joinViaLink = true;
  connect({ type: 'join', code: inviteCode, name: playerName() });
} else if (startParamRoom) {
  joinViaLink = true;
  connect({ type: 'join', code: startParamRoom, name: playerName() });
} else {
  showScreen('menu');
  // Внутри Telegram без явного кода: возможно, игрок тапнул «Играть» по
  // карточке вызова — бот запомнил этот тап, заберём приглашение по tg id.
  if (inTG) connect({ type: 'pending' });
}

loadStats();
setInterval(loadStats, 30000);
loadMenuRooms();
setInterval(loadMenuRooms, 15000);
initVK();

// Пока ждём соперника в лобби — освежаем витрину открытых комнат.
setInterval(() => {
  if (phase === 'placement' && oppName === '' &&
      ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({ type: 'list' }));
  }
}, 5000);

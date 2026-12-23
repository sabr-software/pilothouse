// Pilothouse web app entry: boot, routing, live updates.
//
// A view is a function returning {el, update?(kind), destroy?()}; update
// runs once per frame after store changes (kind 'data' or 'conn').

import { fill } from './dom.js';
import { api, store, subscribe, resync, connect } from './api.js';
import { mountShell, chrome, refreshChrome, setNavigator, toast, onLayout, attention } from './ui.js';
import { syncPush } from './push.js';
import { persistStorage } from './passkey.js';
import { renderPanes } from './panes.js';
import { initKeys, refreshSelection } from './palette.js';
import { todayView } from './views/today.js';
import { sessionView } from './views/session.js';
import { requestView } from './views/request.js';
import { terminalView } from './views/terminal.js';
import { tasksView, taskView, newTaskView } from './views/tasks.js';
import { insightsView } from './views/insights.js';
import { rulesView } from './views/rules.js';
import { settingsView } from './views/settings.js';
import { pairView } from './views/pair.js';
import { reachScreen, unreachable } from './reach.js';

const root = document.getElementById('app');
let main = null;
let view = null;
let current = '/';
let navBack = false; // the next render came from Back: slide the other way
let lastTab = '/'; // the tab a sub-page was opened from: its Back says so
const TAB_NAMES = { '/': 'Today', '/rules': 'Rules', '/settings': 'Settings' };

// [pattern, view, chrome options]. tab: the phone tab that lights up (null
// hides the tab bar); route: the desktop nav item.
const routes = [
  [/^\/$/, () => todayView(), { tab: '/', title: 'today' }],
  // Sessions merged into Today (0.3): old links land there.
  [/^\/sessions$/, () => todayView(), { tab: '/', title: 'today' }],
  [/^\/settings$/, () => settingsView(), { tab: '/settings' }],
  [/^\/rules$/, () => rulesView(), { tab: '/rules' }],
  [/^\/s\/([\w-]+)$/, (m) => sessionView(m[1]), { back: 'Back', tab: null, route: '/', center: 'Report' }],
  [/^\/r\/([\w-]+)$/, (m) => requestView(m[1]), { back: 'Back', tab: null, route: '/', center: 'Decision' }],
  [/^\/s\/([\w-]+)\/terminal$/, (m) => terminalView(m[1]), { back: 'Back', tab: null, route: '/' }],
  [/^\/tasks$/, () => tasksView(), { tab: '/settings', route: '/tasks', back: 'Settings', backTo: '/settings', backOnPhone: true }],
  [/^\/new$/, () => newTaskView(), { back: 'Back', tab: null, route: '/tasks' }],
  [/^\/t\/([\w-]+)$/, (m) => taskView(m[1]), { back: 'Back', tab: null, route: '/tasks' }],
  [/^\/insights$/, () => insightsView(), { tab: '/settings', route: '/insights', back: 'Settings', backTo: '/settings', backOnPhone: true }],
  // Pair again from inside the app (the signing key was lost). The cookie
  // still works, so this can't be the signed-out pair screen.
  [/^\/pair$/, () => pairView({ mode: 'repair', name: store.me && store.me.device.name, onDone: repaired }), { back: 'Back', tab: null, route: '/settings' }],
];

function repaired(me, wantsNotifications) {
  store.me = me;
  keyState();
  refreshChrome();
  navigate(wantsNotifications ? '/settings' : '/', true);
  connect();
  syncPush().catch(() => {});
}

function render(path) {
  if (view && view.destroy) view.destroy();
  const pathname = path.split(/[?#]/)[0] || '/';
  let match = null;
  let entry = routes[0];
  for (const r of routes) {
    match = pathname.match(r[0]);
    if (match) { entry = r; break; }
  }
  if (!match) { history.replaceState(null, '', '/'); match = ['/']; }
  current = match[0];
  if (entry[2].tab && TAB_NAMES[entry[2].tab] && !entry[2].back) lastTab = entry[2].tab;
  chrome(entry[2].back === 'Back' ? { ...entry[2], back: TAB_NAMES[lastTab] || 'Back' } : entry[2]);
  view = entry[1](match);
  // Sub-pages push in from the right and pop back from the left, like the mockup.
  if (view.el && view.el.classList) view.el.classList.add(navBack ? 'nav-back' : entry[2].tab ? 'nav-tab' : 'nav-push');
  navBack = false;
  fill(main, current === '/pair' ? null : attention(), view.el);
  renderPanes(current);
  if (!location.hash) scrollTo(0, 0);
  main.focus({ preventScroll: true });
}

function navigate(path, replace = false) {
  if (path === location.pathname + location.hash && !replace) return;
  if (replace) history.replaceState({ inApp: true }, '', path);
  else history.pushState({ inApp: true }, '', path);
  render(path);
}

/** A path in this app, or '' — "//host/x" and "/\\host/x" start with a slash and are another site. */
function ownPath(url) {
  if (typeof url !== 'string' || !url.startsWith('/')) return '';
  try {
    const u = new URL(url, location.origin);
    return u.origin === location.origin ? u.pathname + u.search + u.hash : '';
  } catch {
    return '';
  }
}

function registerSW() {
  if (!('serviceWorker' in navigator) || !window.isSecureContext) return;
  navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch((e) => console.warn('service worker:', e));
  navigator.serviceWorker.addEventListener('message', (e) => {
    if (e.data && e.data.type === 'navigate') {
      const to = ownPath(e.data.url);
      if (to) navigate(to);
    }
    if (e.data && e.data.type === 'decided') toast(e.data.text, e.data.ok ? 'ok' : 'bad');
    if (e.data && e.data.type === 'stale') promptReload('The app was updated. Reload to use it.');
  });
}

function showPair(code, mode) {
  main = main || mountShell(root);
  chrome({ tab: null, chrome: false });
  const v = pairView({
    code, mode,
    onDone: (me, wantsNotifications) => startApp(me, wantsNotifications ? '/settings' : '/'),
  });
  fill(main, v.el);
  if (v.focus) v.focus();
}

// The version this page's code came from: an upgrade on the computer
// leaves an open page running the old code until it reloads.
let loadedVersion = '';

async function startApp(me, path) {
  store.me = me;
  if (!loadedVersion) loadedVersion = me.version || '';
  main = main || mountShell(root);
  setNavigator(navigate);
  initKeys();
  persistStorage();
  // Signed in with a key that works: /pair or /login isn't where this
  // page should stay (a reload after pairing, a link opened again). Only
  // then wait for the key before rendering; anywhere else, render at once.
  const onPair = /^\/(pair|login)(#|$)/.test(path);
  if (onPair && (await keyState()) === 'ok') path = '/';
  if (!onPair) keyState();
  subscribe((kind) => {
    refreshChrome();
    renderPanes(current);
    if (view && view.update) view.update(kind);
    refreshSelection();
  });
  onLayout(() => render(location.pathname + location.hash));
  history.replaceState({ inApp: false }, '', path);
  render(path);
  try {
    await resync();
  } catch (e) {
    toast(e.message, 'bad');
  }
  connect();
  syncPush().catch(() => {});
}

/**
 * Compares this browser's key with the one the computer has for the
 * device: 'ok', 'missing' or 'mismatch' (a key the computer doesn't know:
 * replaced by a pairing that didn't finish, in versions before 0.4.4).
 */
async function keyState() {
  let state = 'ok';
  if (self.PilothouseKeys && self.PilothouseKeys.load) {
    try {
      const rec = await self.PilothouseKeys.load();
      const want = store.me && store.me.device && store.me.device.public_key;
      state = !rec ? 'missing' : rec.spki && want && rec.spki !== want ? 'mismatch' : 'ok';
    } catch { state = 'missing'; }
  }
  keyKnown(state === 'mismatch', state !== 'ok');
  return state;
}

/**
 * Records what is known about this browser's key and tells whatever shows
 * it. The key is read after the first draw, so a view that is already on
 * screen (Settings) hears about it here.
 */
function keyKnown(mismatch, missing) {
  const changed = store.keyMismatch !== mismatch || store.keyMissing !== missing;
  store.keyMismatch = mismatch;
  store.keyMissing = missing;
  refreshChrome();
  if (changed) dispatchEvent(new CustomEvent('pilothouse:keystate'));
}

addEventListener('pilothouse:nokey', (e) => {
  keyKnown(store.keyMismatch || !!(e.detail && e.detail.mismatch), true);
});

function promptReload(text) {
  toast(text, '', { action: { label: 'Reload', run: () => location.reload() }, ms: 10 * 60000 });
}

// The daemon upgrades behind an app that stays open for days. On resume,
// and when the live stream reconnects (the daemon restarted), compare the
// version this page's code came from with the one the server now reports.
let promptedVersion = '';
async function checkVersion() {
  if (!store.me || !loadedVersion) return;
  try {
    const me = await api('GET', '/api/me');
    if (me.version && me.version !== loadedVersion && me.version !== promptedVersion) {
      promptedVersion = me.version;
      promptReload(`Pilothouse ${me.version} is on your computer. Reload to use it.`);
    }
  } catch { /* offline: the reconnect path handles it */ }
}
addEventListener('visibilitychange', () => { if (!document.hidden) checkVersion(); });
addEventListener('pilothouse:reconnected', checkVersion);

async function boot() {
  registerSW();
  addEventListener('popstate', () => { if (store.me) { navBack = true; render(location.pathname + location.hash); } });
  // A pairing link opened in a tab that already shows /pair changes only the
  // fragment (no reload): pick the code up anyway.
  addEventListener('hashchange', () => {
    if (location.hash.length > 1 && (location.pathname === '/pair' || location.pathname === '/login')) location.reload();
  });
  const path = location.pathname;
  let code = '';
  if (path === '/pair' || path === '/login') {
    // A fragment that isn't URL-encoded text ("#%zz") is no code.
    try { code = decodeURIComponent(location.hash.slice(1)).trim(); } catch { code = ''; }
  }
  if (code) history.replaceState(null, '', path); // never keep the code in history

  if ((path === '/pair' || path === '/login') && code) {
    showPair(code, path === '/login' ? 'login' : 'pair');
    return;
  }
  const me = await reach();
  if (!me) {
    history.replaceState(null, '', '/pair');
    showPair('', 'pair');
    return;
  }
  startApp(me, path === '/login' ? '/' : path + location.hash);
}

const ANSWER_MS = 6000; // how long a try goes on before the message shows
const RETRY_MS = 5000;
const GIVE_UP_MS = 30000;

/**
 * Asks the computer who this device is, for as long as it takes, showing
 * what may be wrong meanwhile. Resolves to null when it isn't paired. A slow
 * try goes on while newer ones start: on a bad connection its answer may
 * still be the first to arrive.
 */
function reach() {
  return new Promise((resolve) => {
    let screen = null;
    let timer = 0;
    let latest = 0;
    let done = false;
    const answered = (me) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      // The page may be the saved copy of an older version: load it again
      // now that the computer answers.
      if (screen && me && firstReload()) location.reload();
      else resolve(me);
    };
    const problem = (e) => {
      clearTimeout(timer);
      if (!screen) {
        main = main || mountShell(root);
        chrome({ tab: null, chrome: false });
        screen = reachScreen(attempt);
        fill(main, screen.el);
      }
      screen.show(e);
      if (unreachable(e)) timer = setTimeout(attempt, RETRY_MS);
    };
    function attempt() {
      if (done) return;
      const n = ++latest;
      if (screen) screen.trying();
      clearTimeout(timer);
      timer = setTimeout(() => problem({ code: 'network' }), ANSWER_MS);
      api('GET', '/api/me', undefined, GIVE_UP_MS).then(answered, (e) => {
        if (e.status === 401) answered(null);
        else if (!done && n === latest) problem(e);
      });
    }
    addEventListener('online', attempt);
    attempt();
  });
}

/** False when this already reloaded in the last minute: a slow connection mustn't loop. */
function firstReload() {
  try {
    const last = Number(sessionStorage.getItem('pilothouse-reach')) || 0;
    if (Date.now() - last < 60000) return false;
    sessionStorage.setItem('pilothouse-reach', String(Date.now()));
    return true;
  } catch {
    return false;
  }
}

boot();

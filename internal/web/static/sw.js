/*
 * Pilothouse service worker: offline shell, Web Push notifications,
 * Allow / Deny actions on permission requests (signed with this device's
 * key via PilothouseKeys.respond), the app badge, and resolved requests:
 * when a request is answered anywhere, its notification is replaced by a
 * short "Answered ✓" one with the same tag — never dropped silently (iOS
 * revokes subscriptions whose pushes show nothing).
 *
 * Push payloads (internal/web/push.go): {kind, title, body, tag, url,
 * request_id, session_id, actions, expires_at} plus, from 0.2,
 * request: {id, checkpoint, summary} and, for withdrawals,
 * type: "resolved" with request_id, status, by. Fields may also arrive
 * nested under `data`.
 */
'use strict';

importScripts('/js/keystore.js');

const CACHE = 'pilothouse-shell-v9';
// Every file the app needs offline. internal/web's tests check that this
// list matches the embedded js/ and css/ files.
const SHELL = [
  '/',
  '/css/fonts.css',
  '/css/app.css',
  '/css/views.css',
  '/css/report.css',
  '/css/decision.css',
  '/fonts/plex-sans-latin.woff2',
  '/fonts/plex-serif-400-latin.woff2',
  '/fonts/plex-serif-500-latin.woff2',
  '/fonts/plex-serif-600-latin.woff2',
  '/fonts/plex-serif-400i-latin.woff2',
  '/fonts/plex-serif-500i-latin.woff2',
  '/fonts/plex-mono-400-latin.woff2',
  '/fonts/plex-mono-500-latin.woff2',
  '/fonts/plex-mono-600-latin.woff2',
  '/fonts/plex-mono-700-latin.woff2',
  '/js/theme.js',
  '/js/keystore.js',
  '/js/app.js',
  '/js/api.js',
  '/js/card.js',
  '/js/desktop.js',
  '/js/diff.js',
  '/js/dom.js',
  '/js/markdown.js',
  '/js/palette.js',
  '/js/panes.js',
  '/js/passkey.js',
  '/js/push.js',
  '/js/reach.js',
  '/js/scan.js',
  '/js/ui.js',
  '/js/views/insights.js',
  '/js/views/pair.js',
  '/js/views/request.js',
  '/js/views/rows.js',
  '/js/views/rules.js',
  '/js/views/session.js',
  '/js/views/settings.js',
  '/js/views/tasks.js',
  '/js/views/terminal.js',
  '/js/views/today.js',
  '/js/proof.js',
  '/vendor/xterm/xterm.mjs',
  '/vendor/xterm/addon-fit.mjs',
  '/vendor/xterm/xterm.css',
  '/vendor/jsqr/jsQR.js',
  '/manifest.webmanifest',
  '/icons/icon.svg',
  '/icons/icon-192.png',
  '/icons/badge-96.png',
];

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

// Network first (the daemon is on loopback or the tailnet, so it's fast and
// always the freshest), falling back to the saved shell. The API is never
// cached. Falling back can't wait for an error: with Tailscale off on the
// computer nothing ever answers, and the app would be a blank page until the
// connection times out, a minute or more later.
const SLOW_MS = 3000;
// The files of one page load come in waves (a module, then its imports).
// Once one has waited in vain the next ones don't, until something answers.
let slowUntil = 0;

self.addEventListener('fetch', (e) => {
  const req = e.request;
  const url = new URL(req.url);
  if (req.method !== 'GET' || url.origin !== self.location.origin || url.pathname.startsWith('/api/')) return;
  if (url.pathname.startsWith('/fonts/')) {
    // A font never changes under its name. The browser keeps it too, so
    // fetching one says nothing about whether the computer answers.
    e.respondWith(caches.open(CACHE).then((c) => c.match(req)).then((hit) => hit || fetch(req)));
    return;
  }
  const answer = { late: false };
  const net = fetch(req).then((res) => {
    if (res.status < 500) slowUntil = 0;
    if (!res.ok || !SHELL.includes(url.pathname)) return res;
    return keep(req, res, answer);
  });
  e.respondWith(shellAnswer(req, net, answer));
  e.waitUntil(net.catch(() => {}));
});

/**
 * Saves a fresh copy. When the page already got the saved one because this
 * took too long, and they differ, the page is told it runs old code.
 */
async function keep(req, res, answer) {
  const copy = res.clone();
  try {
    const cache = await caches.open(CACHE);
    const old = answer.late ? await cache.match(req, { ignoreSearch: true }) : null;
    const changed = old && old.headers.get('ETag') !== copy.headers.get('ETag');
    await cache.put(req, copy);
    if (changed) for (const c of await self.clients.matchAll({ type: 'window' })) c.postMessage({ type: 'stale' });
  } catch { /* no room: the network answer still counts */ }
  return res;
}

async function shellAnswer(req, net, answer) {
  let res = null;
  let failed = null;
  const wait = Date.now() < slowUntil ? 0 : SLOW_MS;
  try {
    res = await Promise.race([net, new Promise((r) => setTimeout(r, wait, null))]);
  } catch (err) {
    failed = err;
  }
  // 5xx: Tailscale Serve answers for a daemon that isn't running.
  if (res && res.status < 500) return res;
  if (!res && !failed) {
    slowUntil = Date.now() + SLOW_MS;
    answer.late = true;
  }
  const cache = await caches.open(CACHE);
  const hit = await cache.match(req, { ignoreSearch: true }) || (req.mode === 'navigate' && await cache.match('/'));
  if (hit) return hit;
  if (failed) throw failed;
  return res || net;
}

// ---------- Push ----------

const ICON = '/icons/icon-192.png';
const BADGE = '/icons/badge-96.png';

/** Flattens a payload: fields may sit at the top level or under `data`. */
function normalize(p) {
  const d = p && typeof p.data === 'object' && p.data ? { ...p, ...p.data } : { ...(p || {}) };
  const req = d.request && typeof d.request === 'object' ? d.request : null;
  d.request_id = d.request_id || (req && req.id) || '';
  d.checkpoint = d.checkpoint || (req && req.checkpoint) || '';
  d.summary = d.summary || (req && req.summary) || '';
  d.resolved = d.type === 'resolved' || d.kind === 'resolved';
  return d;
}

/** Notifications showing this request, whatever tag the server used. */
async function notificationsFor(id, tag) {
  const all = await self.registration.getNotifications();
  return all.filter((n) => (tag && n.tag === tag) || (id && n.data && n.data.request_id === id));
}

/** "Answered ✓ …" for payloads without server-written text. */
function answeredText(status, by) {
  if (status === 'expired') return 'Timed out — handed back to the terminal';
  if (status === 'answered_locally') return 'Answered ✓ in the terminal';
  if (status === 'stepped_aside') return 'Answered ✓ — waiting in the terminal';
  const who = !by ? ''
    : by === 'cli' || by === 'tui' ? ' at the computer'
      : by.startsWith('telegram') ? ' in Telegram'
        : by === 'ntfy' ? ' from ntfy'
          : by.startsWith('policy:') ? ' by a rule'
            : by.startsWith('device:') ? ' on a paired device'
              : by.includes(' ') ? ' ' + by : ''; // already words: "from iPhone"
  return 'Answered ✓' + who;
}

/** The app badge: how many request notifications are still waiting. */
async function updateBadge(count) {
  const nav = self.navigator;
  if (!nav || !('setAppBadge' in nav)) return;
  let n = count;
  if (typeof n !== 'number') {
    const all = await self.registration.getNotifications();
    n = all.filter((x) => x.data && x.data.request_id && !x.data.resolved).length;
  }
  try {
    if (n > 0) await nav.setAppBadge(n);
    else await nav.clearAppBadge();
  } catch { /* not allowed here */ }
}

/**
 * The path a notification opens: `url` when it is a page of this app, else
 * `fallback`. A push names where to go; it never gets to name another site
 * ("//host/…" starts with a slash too).
 */
function appPath(url, fallback) {
  if (typeof url === 'string' && url) {
    try {
      const u = new URL(url, self.location.origin);
      if (u.origin === self.location.origin) return u.pathname + u.search + u.hash;
    } catch { /* not a URL */ }
  }
  return fallback || '/';
}

async function showResolved(d) {
  const id = d.request_id;
  const prev = await notificationsFor(id, d.tag);
  const tag = d.tag || (prev[0] && prev[0].tag) || (id ? 'req-' + id : 'pilothouse');
  const title = (prev[0] && prev[0].title) || d.title || 'Pilothouse';
  // Close copies shown under another tag (0.1 servers tagged with the bare id).
  for (const n of prev) if (n.tag !== tag) n.close();
  // The daemon writes the text ("✓ Allowed", "… — from iPhone"); older
  // payloads only say what happened.
  await self.registration.showNotification(d.title || title, {
    body: d.title && d.body ? d.body : answeredText(d.status, d.by || ''),
    tag,
    renotify: false,
    icon: ICON,
    badge: BADGE,
    timestamp: Date.now(),
    data: { url: appPath(d.url, id ? '/r/' + id : '/'), request_id: id, resolved: true },
  });
  await updateBadge(typeof d.open_count === 'number' ? d.open_count : undefined);
}

async function showRequest(d) {
  const id = d.request_id;
  const isRequest = !!id && (d.kind === 'request' || !!d.checkpoint || d.actions);
  // Buttons only for permission requests: questions and plans need the app.
  const permission = d.checkpoint ? d.checkpoint === 'permission' : !!d.actions;
  const opts = {
    body: d.body || d.summary || '',
    tag: d.tag || (id ? 'req-' + id : 'pilothouse'),
    renotify: true,
    icon: ICON,
    badge: BADGE,
    timestamp: Date.now(),
    requireInteraction: isRequest,
    data: { url: appPath(d.url, id ? '/r/' + id : '/'), request_id: id, checkpoint: d.checkpoint || (permission ? 'permission' : ''), expires_at: d.expires_at || 0 },
  };
  if (id && permission && d.actions !== false) {
    opts.actions = [
      { action: 'allow', title: 'Allow' },
      { action: 'deny', title: 'Deny' },
    ];
  }
  await self.registration.showNotification(d.title || 'Pilothouse', opts);
  if (isRequest) await updateBadge(typeof d.open_count === 'number' ? d.open_count : undefined);
}

// Everything that shows or counts notifications takes its turn. Reading the
// list (for the badge, or to find a request's notification) while another
// push is still putting its notification up makes Chrome forget that one:
// two requests arriving together left one of them without a notification
// the worker could find, answer from or replace.
let turn = Promise.resolve();
function inTurn(fn) {
  const p = turn.then(fn, fn);
  turn = p.catch(() => {});
  return p;
}

self.addEventListener('push', (e) => {
  let p = {};
  try { p = e.data ? e.data.json() : {}; } catch { p = { title: 'Pilothouse', body: e.data && e.data.text() }; }
  const d = normalize(p);
  e.waitUntil(inTurn(() => (d.resolved ? showResolved(d) : showRequest(d))));
});

async function focusOrOpen(to) {
  const url = appPath(to, '/'); // a notification shown by an older worker may hold anything
  const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
  for (const w of wins) {
    if (new URL(w.url).origin !== self.location.origin) continue;
    await w.focus();
    w.postMessage({ type: 'navigate', url });
    return;
  }
  await self.clients.openWindow(url);
}

async function tell(text, ok) {
  const wins = await self.clients.matchAll({ type: 'window' });
  for (const w of wins) w.postMessage({ type: 'decided', text, ok });
}

self.addEventListener('notificationclick', (e) => {
  const n = e.notification;
  const data = n.data || {};
  n.close();
  if ((e.action === 'allow' || e.action === 'deny') && data.request_id) {
    e.waitUntil((async () => {
      const body = e.action === 'allow' ? { behavior: 'allow', scope: 'once' } : { behavior: 'deny', message: 'Denied from a notification.' };
      const res = await self.PilothouseKeys.respond(data.request_id, body);
      if (res.ok) {
        await tell(e.action === 'allow' ? 'Allowed' : 'Denied', true);
        await inTurn(() => updateBadge());
        return;
      }
      if (res.status === 409) {
        await inTurn(async () => {
          await self.registration.showNotification('Already answered', {
            body: 'Someone answered this request on another device.',
            tag: n.tag, renotify: false, icon: ICON, badge: BADGE,
            data: { url: appPath(data.url, '/'), request_id: data.request_id, resolved: true },
          });
          await updateBadge();
        });
        return;
      }
      // Anything else (signed out, clock skew, offline): open the request.
      await focusOrOpen(data.url || '/');
    })());
    return;
  }
  e.waitUntil(Promise.all([focusOrOpen(data.url || '/'), inTurn(() => updateBadge())]));
});

// The app answered a request itself and asks for its notifications to be
// closed (js/push.js): done here, in turn, so the page never reads the list
// while a push is being shown.
self.addEventListener('message', (e) => {
  const m = e.data || {};
  if (m.type !== 'close-request' || typeof m.id !== 'string' || !m.id) return;
  e.waitUntil(inTurn(async () => {
    const all = await self.registration.getNotifications();
    for (const n of all) {
      if (n.tag === 'req-' + m.id || n.tag === m.id || (n.data && n.data.request_id === m.id)) n.close();
    }
  }));
});

self.addEventListener('notificationclose', (e) => {
  e.waitUntil(inTurn(() => updateBadge()));
});

// The push service rotated the subscription: re-subscribe and tell the daemon.
self.addEventListener('pushsubscriptionchange', (e) => {
  const old = e.oldSubscription;
  const key = old && old.options && old.options.applicationServerKey;
  if (!key) return;
  e.waitUntil(self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key })
    .then((sub) => fetch('/api/push/subscribe', {
      method: 'POST', credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Pilothouse': '1' },
      body: JSON.stringify(sub.toJSON()),
    }))
    .catch(() => {}));
});

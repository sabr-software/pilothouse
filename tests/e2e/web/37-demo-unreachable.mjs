// 37. Opening the app while the computer can't be reached: a message, never
// a blank page. The app is reached through a proxy that can stop answering
// (Tailscale off on the computer), refuse connections, or answer 502
// (Tailscale Serve with no daemon behind it).
//
//   PH_TMP=… PH_SHOTS=… node 37-demo-unreachable.mjs
import http from 'node:http';
import path from 'node:path';
import { startDemo, login, check, summary, scheme, axe, PHONE, SHOTS } from './demo-lib.mjs';

const demo = await startDemo();
const target = new URL(demo.base);
let mode = 'pass'; // pass | hang | 502 | drop
let changed = false; // answer the page and /css/app.css late, the latter with another version
let slowMe = 0; // answer /api/me this many ms late
const open = new Set();
const proxy = http.createServer((req, res) => {
  if (mode === 'hang') return;
  if (mode === 'drop') { req.socket.destroy(); return; }
  if (mode === '502') { res.writeHead(502).end(); return; }
  const forward = () => {
    const headers = { ...req.headers, host: target.host };
    if (headers.origin) headers.origin = target.origin;
    if (changed) delete headers['if-none-match'];
    const up = http.request({ host: target.hostname, port: target.port, path: req.url, method: req.method, headers }, (r) => {
      const h = { ...r.headers };
      if (changed && req.url === '/css/app.css') h.etag = '"other"';
      res.writeHead(r.statusCode, h);
      r.pipe(res);
    });
    up.on('error', () => res.destroy());
    res.on('close', () => up.destroy());
    req.pipe(up);
  };
  if (changed && ['/', '/css/app.css'].includes(req.url)) setTimeout(forward, 4000);
  else if (slowMe && req.url === '/api/me') setTimeout(forward, slowMe);
  else forward();
});
proxy.on('connection', (s) => { open.add(s); s.on('close', () => open.delete(s)); });
await new Promise((r) => proxy.listen(0, '127.0.0.1', r));
const base = `http://127.0.0.1:${proxy.address().port}`;
const setMode = (m) => { mode = m; for (const s of open) s.destroy(); };

const browser = await demo.browser();
let page = await browser.newPage();
await scheme(page, 'light');
await page.setViewport(PHONE);
await login(page, { ...demo, base });
await page.evaluate(async () => {
  await navigator.serviceWorker.ready;
  if (!navigator.serviceWorker.controller) await new Promise((r) => navigator.serviceWorker.addEventListener('controllerchange', r, { once: true }));
});

/** Opens the app anew, as from the Home Screen; resolves to the seconds until sel shows. */
async function reopen(sel, at = '/') {
  await page.close();
  page = await browser.newPage();
  await scheme(page, 'light');
  await page.setViewport(PHONE);
  const t = Date.now();
  page.goto(base + at, { waitUntil: 'domcontentloaded', timeout: 60000 }).catch(() => {});
  const ok = await page.waitForSelector(sel, { timeout: 30000 }).then(() => true, () => false);
  return ok ? (Date.now() - t) / 1000 : Infinity;
}
const words = () => page.$eval('.reach', (e) => e.innerText);
const comesBack = () => page.waitForSelector('main .page-title', { timeout: 20000 }).then(() => true, () => false);

// ---- Nothing answers ----
setMode('hang');
let mark = await reopen('.boot .mark, .reach');
check('no answer: the app’s own page is up within 5 s', mark < 5, `${mark} s`);
let took = await reopen('.reach');
let said = took < Infinity ? await words() : '';
check('no answer: a message within 12 s', took < 12, `${took} s`);
check('no answer on this computer: says what to start', /isn’t running/.test(said) && /pilothouse service start/.test(said), said);
await page.screenshot({ path: path.join(SHOTS, '37-local.png') });
await page.evaluate(() => { document.querySelector('.reach h1').dataset.same = '1'; });
await page.click('.reach .btn');
const trying = await page.$eval('.reach .btn', (b) => b.textContent);
check('Try again shows that it is trying', trying === 'Trying…', trying);
await page.waitForFunction(() => document.querySelector('.reach .btn').textContent === 'Try again', { timeout: 15000 });
check('another failed try doesn’t redraw the message', await page.$eval('.reach h1', (e) => e.dataset.same === '1'));
setMode('pass');
check('it opens by itself once the computer answers', await comesBack());

// A page deeper in the app gets the same.
setMode('hang');
took = await reopen('.reach', '/settings');
check('no answer, deep link: a message', took < 12, `${took} s`);
setMode('pass');
check('and the page that was asked for opens', await comesBack() && await page.evaluate(() => location.pathname === '/settings'));

// ---- The gateway answers, the daemon doesn't ----
setMode('502');
took = await reopen('.reach');
said = took < Infinity ? await words() : '';
check('502: a message at once', took < 3, `${took} s`);
check('502: says Pilothouse isn’t running', /isn’t running/.test(said) && /Your computer answered/.test(said), said);
setMode('pass');
check('502: opens by itself afterwards', await comesBack());

// ---- Refused ----
setMode('drop');
took = await reopen('.reach');
check('refused: a message at once', took < 3, `${took} s`);
setMode('pass');
check('refused: opens by itself afterwards', await comesBack());

// ---- What it says on a phone ----
const texts = await page.evaluate(async () => {
  const { reachText } = await import('/js/reach.js');
  const net = { code: 'network', status: 0 };
  return {
    tailnet: reachText(net, 'mac.tail1234.ts.net', true),
    offline: reachText(net, 'mac.tail1234.ts.net', false),
    other: reachText({ status: 500, message: 'database is locked' }, 'mac.tail1234.ts.net', true),
  };
});
check('over Tailscale: names Tailscale at both ends', texts.tailnet.title === 'Can’t reach your computer' && texts.tailnet.steps.filter((s) => /Tailscale/.test(s)).length === 2, JSON.stringify(texts.tailnet));
check('phone offline: says so', texts.offline.title === 'You’re offline', JSON.stringify(texts.offline));
check('another error: gives its own words', texts.other.body === 'database is locked', JSON.stringify(texts.other));

for (const theme of ['light', 'dark']) {
  await scheme(page, theme);
  for (const width of [320, 390]) {
    await page.setViewport({ ...PHONE, width });
    await page.evaluate(async (key) => {
      const { reachScreen } = await import('/js/reach.js');
      const s = reachScreen(() => {});
      s.show({ code: 'network', status: 0 });
      const { reachText } = await import('/js/reach.js');
      const t = reachText({ code: 'network', status: 0 }, 'mac.tail1234.ts.net', true);
      s.el.querySelector('h1').textContent = t.title;
      s.el.querySelector('p').textContent = t.body;
      const li = s.el.querySelector('li');
      const ul = s.el.querySelector('ul');
      ul.replaceChildren(...t.steps.map((x) => { const c = li.cloneNode(true); c.textContent = x; return c; }));
      document.querySelector('main').replaceChildren(s.el);
      document.body.dataset.shot = key;
    }, `${theme}-${width}`);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
    check(`tailnet message fits ${width} px, ${theme}`, !wide);
    await page.screenshot({ path: path.join(SHOTS, `37-tailnet-${width}-${theme}.png`) });
  }
  const bad = await axe(page);
  check(`accessible, ${theme}`, !bad.length, JSON.stringify(bad).slice(0, 300));
}

// ---- Slow, and updated meanwhile: the saved copy opens, then says so ----
await scheme(page, 'light');
changed = true;
took = await reopen('main .page-title');
check('slow connection: the saved copy opens', took < 12, `${took} s`);
const told = await page.waitForFunction(() => /The app was updated/.test(document.body.innerText), { timeout: 10000 }).then(() => true, () => false);
check('slow connection: offers a reload when the saved copy was old', told);
changed = false;

// ---- Every answer slower than a try: the app opens, and doesn't loop ----
slowMe = 8000;
took = await reopen('.reach');
let loads = 0;
page.on('domcontentloaded', () => { loads++; });
check('very slow answers: the message, then the app', took < 12 && await page.waitForSelector('main .page-title', { timeout: 30000 }).then(() => true, () => false), `${took} s`);
check('very slow answers: at most one reload', loads <= 1, String(loads));
slowMe = 0;

for (const s of open) s.destroy();
proxy.close();
await demo.stop();
process.exit(summary() ? 1 : 0);

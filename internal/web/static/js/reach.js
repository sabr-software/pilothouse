// What the app shows while it can't reach the computer. The usual cause is
// Tailscale being off at one end, which doesn't fail: it just never answers.

import { h, fill, icon } from './dom.js';

// A gateway answered (Tailscale Serve), so the computer is on and connected,
// but nothing is listening behind it.
const GATEWAY = new Set([502, 503, 504]);

/** Worth trying again without being asked: nothing answered, or only the gateway did. */
export const unreachable = (e) => e.code === 'network' || GATEWAY.has(e.status);

/**
 * Words for a failed start: {title, body, steps}. host is the address this
 * page came from, online what the browser says about its own connection.
 */
export function reachText(e, host, online) {
  if (GATEWAY.has(e.status)) {
    return {
      title: 'Pilothouse isn’t running',
      body: 'Your computer answered, but Pilothouse on it didn’t.',
      steps: ['On your computer, open a terminal and run “pilothouse service start”.'],
    };
  }
  if (e.code !== 'network') return { title: 'Pilothouse couldn’t start', body: e.message, steps: [] };
  if (/^(localhost|127\.0\.0\.1|\[::1\])$/.test(host)) {
    return {
      title: 'Pilothouse isn’t running',
      body: 'Nothing answered on this computer.',
      steps: ['Open a terminal and run “pilothouse service start”.'],
    };
  }
  if (!online) {
    return { title: 'You’re offline', body: 'This device has no internet connection.', steps: [] };
  }
  const tailnet = host.endsWith('.ts.net');
  return {
    title: 'Can’t reach your computer',
    body: tailnet ? 'This app connects to it through Tailscale. Check that:' : 'Check that:',
    steps: [
      'Your computer is on and awake.',
      ...(tailnet ? ['Tailscale is connected on your computer. It can stay off after a restart.', 'Tailscale is connected on this device.'] : []),
      'Pilothouse is running: “pilothouse status” in a terminal on your computer.',
    ],
  };
}

/**
 * The screen for a failed start: show(error) says what is wrong, trying()
 * marks another try. The words are redrawn only when they change, so a
 * screen reader doesn't read them again every few seconds.
 */
export function reachScreen(retry) {
  const words = h('div', { class: 'empty', role: 'status' });
  const button = h('button', { class: 'btn primary block', type: 'button', onclick: retry });
  let shown = '';
  return {
    el: h('div', { class: 'view pair reach' }, words, button),
    trying() { button.textContent = 'Trying…'; },
    show(e) {
      button.textContent = 'Try again';
      const t = reachText(e, location.hostname, navigator.onLine);
      const key = JSON.stringify(t);
      if (key === shown) return;
      shown = key;
      fill(words,
        h('div', { class: 'halo', 'aria-hidden': 'true' }, icon('wifiOff')),
        h('h1', null, t.title),
        h('p', null, t.body),
        t.steps.length ? h('ul', { class: 'teach' }, t.steps.map((s) => h('li', null, s))) : null,
        unreachable(e) ? h('p', { class: 'hint' }, 'It opens by itself once your computer answers. You don’t need to pair again.') : null);
    },
  };
}

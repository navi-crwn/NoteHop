// The line around what the keyboard is on: every control that Tab reaches has one, in every colour set, with at least
// 3:1 against what is next to it, and no box around it cuts it off. Also in menus, in dialogs, on a phone, and with the
// colours of the operating system (forced colours).
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-focus.js
const { chromium } = require('playwright');
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));

// What the eye gets for the focused element: { id, ratio, cut, seen }. The line may be drawn by a parent (a field with a
// prefix) or by the element after it (a hidden tick box and its label).
function measure() {
  const e = document.activeElement;
  if (!e || e === document.body) return null;
  const cv = window.__cv || (window.__cv = document.createElement('canvas').getContext('2d', { willReadFrequently: true }));
  const rgba = s => { cv.clearRect(0, 0, 1, 1); cv.fillStyle = '#000'; cv.fillStyle = s; cv.fillRect(0, 0, 1, 1); const d = cv.getImageData(0, 0, 1, 1).data; return [d[0], d[1], d[2], d[3] / 255]; };
  const over = (a, b) => [0, 1, 2].map(i => a[i] * a[3] + b[i] * (1 - a[3])).concat(1);
  const ground = x => {
    const layers = [];
    for (; x; x = x.parentElement) { const c = rgba(getComputedStyle(x).backgroundColor); if (c[3] > 0) layers.push(c); if (c[3] === 1) break; }
    let r = rgba(getComputedStyle(document.body).backgroundColor); while (layers.length) r = over(layers.pop(), r); return r;
  };
  const lum = c => { const f = c.slice(0, 3).map(v => { v /= 255; return v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; }); return .2126 * f[0] + .7152 * f[1] + .0722 * f[2]; };
  const ratio = (a, b) => (Math.max(lum(a), lum(b)) + .05) / (Math.min(lum(a), lum(b)) + .05);
  const cands = [e]; for (let q = e.parentElement, k = 0; q && k < 3; q = q.parentElement, k++) cands.push(q);
  if (e.nextElementSibling) cands.push(e.nextElementSibling);
  let best = 0, cut = '';
  for (const x of cands) {
    const s = getComputedStyle(x), width = parseFloat(s.outlineWidth), off = parseFloat(s.outlineOffset);
    if (s.outlineStyle === 'none' || width < 1.5) continue;
    const b = ground(off < 0 ? x : x.parentElement || x), v = ratio(over(rgba(s.outlineColor), b), b);
    if (v <= best) continue;
    best = v; cut = '';
    const box = x.getBoundingClientRect(), m = off + width - .5;
    for (let y = x.parentElement; m > 0 && y && y !== document.body; y = y.parentElement) {
      const o = getComputedStyle(y);
      if (o.overflowX !== 'visible' || o.overflowY !== 'visible') {
        const c = y.getBoundingClientRect();
        if (box.left - m < c.left || box.right + m > c.right || box.top - m < c.top || box.bottom + m > c.bottom) { cut = y.id || y.className || y.tagName; break; }
      }
      if (o.position === 'fixed') break;
    }
  }
  const seen = !!e.__seen; e.__seen = 1;
  return { id: e.tagName.toLowerCase() + (e.id ? '#' + e.id : '') + (typeof e.className === 'string' && e.className ? '.' + e.className.trim().split(/\s+/).join('.') : ''), ratio: Math.round(best * 100) / 100, cut: String(cut), seen };
}

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  const user = 'focus' + Date.now().toString(36); let state = null, note = '';
  const walk = async (p, bad) => {
    let n = 0;
    for (let i = 0; i < 220; i++) {
      await p.keyboard.press('Tab');
      const r = await p.evaluate(measure);
      if (!r) continue;
      if (r.seen) break;
      n++;
      if (r.ratio < 3 || r.cut) bad.push(`${r.id} ${r.ratio}${r.cut ? ' cut by ' + r.cut : ''}`);
    }
    return n;
  };
  const run = async (label, opt, palette) => {
    try {
      const c = await b.newContext(Object.assign({ viewport: { width: 1280, height: 900 } }, opt, state ? { storageState: state } : {}));
      await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
      await c.addCookies([{ name: 'hop_palette', value: palette, url: BASE }, { name: 'hop_theme', value: opt.colorScheme, url: BASE }]);
      const p = await c.newPage(); p.on('dialog', d => d.accept().catch(() => {}));
      if (!state) {
        await p.goto(BASE + '/register?lang=en'); await p.fill('#username', user); await p.fill('#password', 'focus-password-1'); await p.fill('#password2', 'focus-password-1');
        await p.click('#auth-form button[type=submit]'); await p.waitForURL(/dashboard/, { timeout: 30000 });
        await p.goto(BASE + '/new'); await p.fill('#title', 'Trip'); await p.fill('.ed-src', '- [ ] one\n\n[link](https://example.test)\n'); await p.click('#create'); await p.waitForURL(/#k=/); note = p.url().replace('&edit=1', '');
        state = await c.storageState();
      }
      const stops = [['/new', null], ['/new, options', '#adv-btn'], [note, null], [note, '#more-menu > button'], [note, '#act-share'], ['/dashboard', null], ['/security', null], ['/faq', null]];
      let n = 0; const bad = [];
      for (const [url, open] of stops) {
        await p.goto('about:blank'); await p.goto(url.startsWith('http') ? url : BASE + url.split(',')[0]); await p.waitForTimeout(500);
        if (open) { if (!await p.locator(open).isVisible()) continue; await p.click(open); await p.waitForTimeout(400); }
        const here = []; n += await walk(p, here); here.forEach(x => bad.push(url.replace(/#.*/, '').replace(BASE, '') + (open ? ' ' + open : '') + ': ' + x));
      }
      ok(`${label}: every control shows where the keyboard is`, n > 60 && !bad.length, `${n} controls` + (bad.length ? '; ' + [...new Set(bad)].slice(0, 6).join('; ') : ''));
      await c.close();
    } catch (e) { ok(label + ': could not run', false, e.message.split('\n')[0]); }
  };
  for (const palette of ['classic', 'mist', 'sand']) for (const colorScheme of ['light', 'dark']) await run(`${palette}, ${colorScheme}`, { colorScheme }, palette);
  await run('phone', { colorScheme: 'light', viewport: { width: 360, height: 740 } }, 'classic');
  await run('forced colours', { colorScheme: 'light', forcedColors: 'active' }, 'classic');
  await b.close();
  console.log(R.join('\n'));
  const fails = R.filter(r => r.startsWith('FAIL')).length;
  console.log(`\n${R.length - fails} passed, ${fails} failed`);
  process.exit(fails ? 1 : 0);
})();

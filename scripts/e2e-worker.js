// Without a connection: the pages and notes that were opened before open again, and notes that must not be kept are not.
// The browser reaches the server through a line that this script cuts, so the service worker is cut off as well.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-worker.js
const { chromium } = require('playwright');
const net = require('net'), vm = require('vm');
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));

(async () => {
  // The file as the server sends it: a worker that cannot be read is dropped by the browser without a word.
  const sw = await (await fetch(BASE + '/sw.js')).text();
  let bad = ''; try { new vm.Script(sw); } catch (e) { bad = e.message; }
  ok('sw.js can be read, with its version filled in', !bad && !sw.includes('__VERSION__') && sw.length > 1000, bad);

  const to = new URL(BASE), socks = new Set(); let cut = false;
  const line = net.createServer(c => {
    if (cut) return c.destroy();
    const u = net.connect(+to.port || 80, to.hostname); socks.add(c);
    c.pipe(u); u.pipe(c); [c, u].forEach(s => { s.on('error', () => { c.destroy(); u.destroy(); }); s.on('close', () => { c.destroy(); u.destroy(); socks.delete(c); }); });
  });
  await new Promise(r => line.listen(0, '127.0.0.1', r));
  const B = 'http://127.0.0.1:' + line.address().port;

  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  try {
    const c = await b.newContext(); await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
    const p = await c.newPage(); const errs = []; p.on('pageerror', e => errs.push(e.message));
    await p.goto(B + '/?lang=en'); await p.evaluate(() => navigator.serviceWorker.ready); await p.waitForTimeout(500);
    ok('the worker runs', await p.evaluate(() => !!navigator.serviceWorker.controller));

    const make = async (text, set) => {
      await p.goto(B + '/new'); await p.waitForSelector('.ed-src'); await p.fill('.ed-src', text); if (set) await set();
      await p.click('#create'); await p.waitForURL(/\/n\/|#k=/); await p.waitForSelector('#note:not(.hide)'); return p.url();
    };
    const plain = await make('# Trip\n\nThe train leaves at nine.');
    const pages = ['/', '/new', '/faq', '/diff', '/about'];
    for (const x of pages) { await p.goto(B + x); await p.waitForTimeout(250); }
    await p.goto('about:blank'); await p.goto(plain); await p.waitForSelector('#note:not(.hide)'); await p.waitForTimeout(500);
    const once = await make('Three times only.', () => p.evaluate(() => document.querySelector('[name=opens][value="3"]').click()));
    await p.goto('about:blank'); await p.goto(once); await p.waitForTimeout(800);
    const kept = await p.evaluate(async () => { const k = await (await caches.open('nh-data')).keys(); return k.map(r => new URL(r.url).pathname); });
    const id = u => new URL(u).pathname.split('/').pop();
    ok('a note is kept for later, a note that ends after some views is not', kept.includes('/__open/' + id(plain)) && !kept.includes('/__open/' + id(once)), kept.join(' '));

    cut = true; socks.forEach(s => s.destroy());
    for (const x of pages) {
      await p.goto(B + x); await p.waitForTimeout(300);
      const s = await p.evaluate(() => ({ page: document.body.dataset.page, css: getComputedStyle(document.documentElement).getPropertyValue('--accent').trim(), js: !!window.NH }));
      ok('no connection: ' + x + ' opens with its style and scripts', s.page !== 'offline' && !!s.css && s.js, JSON.stringify(s));
    }
    await p.goto('about:blank'); await p.goto(plain); await p.waitForSelector('#note:not(.hide)', { timeout: 8000 }).catch(() => {});
    const text = await p.evaluate(() => document.body.innerText);
    ok('no connection: the note opens and says from when it is', /The train leaves at nine/.test(text) && /Offline: showing the copy saved/.test(text), text.slice(0, 200));
    await p.goto(B + '/contact'); ok('no connection: a page never opened says so', await p.evaluate(() => /You.re offline/.test(document.body.innerText)));

    cut = false; await p.goto(B + '/contact');
    ok('connection back: the page itself opens', await p.evaluate(() => !/You.re offline/.test(document.body.innerText)));
    ok('no page errors', !errs.length, errs.join(' | '));
  } catch (e) { ok('could not run', false, e.message.split('\n')[0]); }
  await b.close(); line.close(); socks.forEach(s => s.destroy());
  console.log(R.join('\n'));
  const fails = R.filter(r => r.startsWith('FAIL')).length;
  console.log(`\n${R.length - fails} passed, ${fails} failed`);
  process.exit(fails ? 1 : 0);
})();

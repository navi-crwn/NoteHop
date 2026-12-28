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

  const to = new URL(BASE), socks = new Set(); let cut = false, hang = false;
  const line = net.createServer(c => {
    if (cut) return c.destroy();
    if (hang) { socks.add(c); c.on('error', () => {}); c.resume(); return; } // the line is there, and nobody answers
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

    cut = false; hang = true;
    const timed = async (url, sel) => { const t = Date.now(); await p.goto('about:blank'); await p.goto(url, { timeout: 15000 }).catch(() => {}); if (sel) await p.waitForSelector(sel, { timeout: 15000 }).catch(() => {}); return Date.now() - t; };
    let ms = await timed(B + '/faq'); ok('nobody answers: a page opened before is there after some seconds', ms < 9000 && await p.evaluate(() => document.body.dataset.page === 'faq'), ms + ' ms');
    ms = await timed(plain, '#note:not(.hide)'); ok('nobody answers: the note opens too, without waiting again for each part', ms < 9000 && await p.evaluate(() => /The train leaves at nine/.test(document.body.innerText)), ms + ' ms');
    await p.goto(B + '/privacy', { timeout: 28000 }).catch(() => {}); ok('nobody answers: a page never opened says so in the end', await p.evaluate(() => /You.re offline/.test(document.body.innerText)));
    hang = false; socks.forEach(s => s.destroy());

    // Signed in, then out on this device or at the hub: the stored pages of the account are not shown again.
    const user = 'w' + Date.now().toString(36);
    await p.goto(B + '/register'); await p.fill('#username', user); await p.fill('#password', 'worker-password-1'); await p.fill('#password2', 'worker-password-1');
    await p.click('#auth-form button[type=submit]'); await p.waitForURL(/dashboard/, { timeout: 30000 });
    const signedIn = () => p.evaluate(u => getComputedStyle(document.documentElement).visibility !== 'hidden' && (!!document.body.dataset.user || document.body.innerText.includes(u)), user);
    for (const x of ['/dashboard', '/faq', '/about']) { await p.goto(B + x); await p.waitForTimeout(400); }
    await c.addCookies([{ name: 'nh_out', value: '1', url: B }]); // the hub signed the account out while no page was open
    cut = true; socks.forEach(s => s.destroy()); await p.goto(B + '/dashboard'); await p.waitForTimeout(1500);
    ok('signed out by the hub, no connection: the stored list is not shown', !await signedIn());
    cut = false;
    for (const x of ['/dashboard', '/faq', '/about']) { await p.goto(B + x); await p.waitForTimeout(400); }
    ok('(signed in again for the next check)', await signedIn());
    await p.click('#menu > button'); await p.click('#logout'); await p.waitForFunction(() => !document.body.dataset.user); await p.waitForTimeout(500);
    let seen = '';
    for (const how of ['cut', 'hang']) {
      if (how === 'cut') cut = true; else { cut = false; hang = true; }
      socks.forEach(s => s.destroy());
      for (let i = 0; i < 3; i++) { await p.goBack({ timeout: 8000, waitUntil: 'commit' }).catch(() => {}); await p.waitForTimeout(600); seen += how + ' ' + p.url().replace(B, '') + ' ' + await signedIn().catch(() => 'loading') + '; '; }
      for (let i = 0; i < 3; i++) await p.goForward({ timeout: 8000, waitUntil: 'commit' }).catch(() => {});
    }
    ok('signed out, no connection: Back shows nothing of the account', !/true/.test(seen), seen);
    hang = false; socks.forEach(s => s.destroy());

    // a step of Back or Forward may still be on its way: it would stop the visit
    cut = false; await p.waitForTimeout(1500); await p.goto(B + '/contact').catch(async () => { await p.waitForTimeout(1500); await p.goto(B + '/contact'); });
    ok('connection back: the page itself opens', await p.evaluate(() => !/You.re offline/.test(document.body.innerText)));
    ok('no page errors', !errs.length, errs.join(' | '));
  } catch (e) { ok('could not run', false, e.message.split('\n')[0]); }
  await b.close(); line.close(); socks.forEach(s => s.destroy());
  console.log(R.join('\n'));
  const fails = R.filter(r => r.startsWith('FAIL')).length;
  console.log(`\n${R.length - fails} passed, ${fails} failed`);
  process.exit(fails ? 1 : 0);
})();

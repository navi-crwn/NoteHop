// Browser checks for a shared computer: after "Lock" or "Sign out" nothing in the browser opens the account's notes,
// while a guest's own notes, unsaved text and a key that is saved nowhere else stay.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-signout.js
const { chromium } = require('playwright');
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = [], errs = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));
const PASS = 'signout-password-1';

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  const c = await b.newContext({ locale: 'en-US' });
  await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
  const p = await c.newPage();
  p.setDefaultTimeout(15000);
  p.on('pageerror', e => errs.push(e.message + ' ' + p.url()));
  // The question on "Sign out" is the browser's own dialog where hel.ink is out of reach, else the family's dialog.
  let asked = '', answer = false;
  p.on('dialog', d => { if (d.type() === 'beforeunload') return d.accept(); asked = d.message(); return answer ? d.accept() : d.dismiss(); });
  // Everything the browser keeps, as one text: the keys of a note must not be in it.
  const kept = () => p.evaluate(async () => {
    let s = JSON.stringify(Object.assign({}, localStorage)) + JSON.stringify(Object.assign({}, sessionStorage));
    for (const n of await caches.keys()) { const c = await caches.open(n); for (const r of await c.keys()) s += r.url + (/__/.test(r.url) ? await (await c.match(r)).text() : ''); }
    return s;
  });
  const write = async (title, enc) => {
    await p.goto(BASE + '/new');
    if (!enc) await p.evaluate(() => document.querySelector('[name=kind][value=basic]').click());
    await p.fill('#title', title); await p.fill('.ed-src', 'text of ' + title);
    await p.click('#create'); await p.waitForURL(/#k=/); await p.waitForSelector('#note:not(.hide)');
    const u = new URL(p.url()), f = new URLSearchParams(u.hash.slice(1));
    return { token: u.pathname.slice(1), k: f.get('k'), a: f.get('a'), url: p.url(), title };
  };
  const has = (s, n) => [n.k, n.a, n.title].filter(x => x && s.includes(x)).length;
  const signIn = async (name, page) => {
    await p.goto(BASE + '/' + page); await p.fill('#username', name); await p.fill('#password', PASS);
    if (page === 'register') await p.fill('#password2', PASS);
    await p.click('#auth-form button[type=submit]'); await p.waitForURL(/dashboard/, { timeout: 30000 });
  };
  const lock = async () => { await p.goto(BASE + '/dashboard'); await p.click('#menu > button'); await p.click('#menu-vault'); await p.waitForFunction(() => !localStorage.nh_vault); await p.waitForLoadState('networkidle'); };
  const out = async from => { await p.goto(BASE + from); await p.click('#menu > button'); await p.click('#logout'); };

  try {
    const guest = await write('guest note', true);
    const user = 's' + Date.now().toString(36);
    await signIn(user, 'register');
    const enc = await write('locked secret', true), basic = await write('basic page', false);
    ok('a note whose key is in the account is not kept in the browser as well', has(await kept(), enc) === 0 && has(await kept(), basic) < 3, String(has(await kept(), enc)));
    // An entry from before this version: the list has the note although the account has its key.
    await p.evaluate(n => NH.recent.add({ token: n.token, k: n.k, a: n.a, t: n.title, created: 1, expires: 0 }), enc);
    await lock();
    let s = await kept();
    ok('after Lock: the browser has no key and no title of the note', has(s, enc) === 0, String(has(s, enc)));
    ok('after Lock: the guest note is still there', has(s, guest) === 3);

    // Written while the vault is closed: this browser has the only copy of the key.
    const only = await write('only here', true);
    await p.goto(BASE + '/dashboard'); await p.waitForLoadState('networkidle');
    ok('written with a locked vault: the key stays', has(await kept(), only) === 3);
    await p.evaluate(() => localStorage.setItem('nh_test_draft', 'unsaved'));
    await out('/faq'); await p.waitForTimeout(1500);
    const dlg = p.locator('dialog.hop-dialog[open]');
    if (await dlg.count()) { asked = await dlg.textContent(); await p.keyboard.press('Escape'); await p.waitForTimeout(300); }
    ok('Sign out says that a key is only here', /still open after you sign out: 1\./.test(asked), asked.slice(0, 200));
    ok('Cancel: still signed in, key still here', (await p.evaluate(() => fetch('/api/me').then(r => r.status))) === 200 && has(await kept(), only) === 3);

    // With the vault open the key goes into the account by itself, and the browser lets go of it.
    await p.goto(BASE + '/vault?next=/dashboard'); await p.waitForLoadState('networkidle');
    await p.fill('input[type=password]', PASS); await p.click('form button[type=submit]'); await p.waitForFunction(() => !!localStorage.nh_vault); await p.waitForURL(/dashboard/);
    // Other tabs: the vault, a note with a change nobody saved yet, and a new note somebody is writing.
    const tab = async (url, sel) => { const q = await c.newPage(); q.on('pageerror', e => errs.push(e.message + ' ' + q.url())); q.on('dialog', d => d.accept()); await q.goto(url); await q.waitForSelector(sel); return q; };
    const list1 = await tab(BASE + '/dashboard?view=vault', '#mine .note-link'), half = await tab(BASE + '/new', '.ed-src');
    await half.fill('.ed-src', 'half a thought');
    await p.goto(enc.url + '&edit=1'); await p.waitForSelector('#note:not(.hide)');
    const writing = await tab(enc.url + '&edit=1', '.ed-src'); await writing.waitForTimeout(500);
    await writing.fill('.ed-src', 'text of locked secret, changed'); // saved by itself after a moment
    await out('/faq'); await p.waitForFunction(() => !document.body.dataset.user);
    s = await kept();
    ok('after Sign out: none of the account\'s notes can be opened from the browser', has(s, enc) + has(s, only) + (s.includes(basic.a) ? 1 : 0) === 0 && !s.includes('nh_vault'), [has(s, enc), has(s, only), s.includes(basic.a)].join());
    ok('after Sign out: guest note and unsaved text stay', has(s, guest) === 3 && s.includes('nh_test_draft'));
    await writing.waitForURL(/\/login/, { timeout: 12000 }).catch(() => {}); await list1.waitForURL(/\/login/).catch(() => {});
    ok('other tabs: the list and the note are closed', /login/.test(list1.url()) && /login/.test(writing.url()), list1.url() + ' ' + writing.url());
    ok('other tabs: a text nobody saved stays', await half.inputValue('.ed-src') === 'half a thought');
    let seen = '';
    for (let i = 0; i < 4; i++) { await p.goBack().catch(() => {}); await p.waitForTimeout(700); seen += p.url().replace(BASE, '') + ' ' + await p.evaluate(() => /locked secret|only here/.test(document.body.innerText + [...document.querySelectorAll('input, textarea')].map(x => x.value).join())) + '; '; }
    ok('Back shows nothing of the account', !/true/.test(seen), seen);
    s = await kept(); ok('and leaves nothing behind', has(s, enc) + has(s, only) === 0 && !s.includes(user), String(s.includes(user)));
    await p.goto(BASE + '/new'); await p.waitForTimeout(300);
    const list = await p.textContent('#recent-list');
    ok('the new-note page lists the guest note only', list.includes('guest note') && !/secret|only here|basic page/.test(list), list);

    await signIn(user, 'login'); await p.goto(BASE + '/dashboard?view=vault'); await p.waitForSelector('#mine .note-link');
    const mine = await p.textContent('#mine');
    ok('signed in again: every note is back with its title', mine.includes('locked secret') && mine.includes('only here'), mine.slice(0, 200));
    await p.goto(only.url); await p.waitForSelector('#note:not(.hide)');
    ok('and opens', (await p.textContent('#note')).includes('text of only here'));
    await p.goto(enc.url); await p.waitForSelector('#note:not(.hide)');
    ok('the change from the other tab was saved', (await p.textContent('#note')).includes('secret, changed'));

    // Signed out by the hub: the server ends the session and leaves a cookie, no page of ours is open.
    ok('the vault is open again', await p.evaluate(() => !!localStorage.nh_vault));
    await c.clearCookies(); await c.addCookies([{ name: 'nh_out', value: '1', url: BASE }]);
    await p.goto(BASE + '/faq'); await p.waitForTimeout(500);
    ok('signed out by the hub: the next page forgets the vault key', await p.evaluate(() => !localStorage.nh_vault && !/nh_out=1/.test(document.cookie)));
  } catch (e) { ok('FATAL', false, String(e.stack || e).slice(0, 600)); }
  ok('no page errors', errs.length === 0, errs.slice(0, 3).join(' ; '));
  console.log(R.join('\n'));
  await b.close();
  process.exit(R.some(x => x.startsWith('FAIL')) ? 1 : 0);
})();

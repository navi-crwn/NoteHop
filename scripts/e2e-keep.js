// Browser checks for what must stay with a note: inbox messages when the inbox goes off and on, ticks when the note
// changes type, ticks and replies in an export and the import of it, and the limits of a note on its copies.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-keep.js
const { chromium } = require('playwright');
const fs = require('fs');
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = [], errs = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  const page = async () => {
    const c = await b.newContext({ locale: 'en-US', acceptDownloads: true, permissions: ['clipboard-read', 'clipboard-write'] });
    await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
    const p = await c.newPage();
    p.setDefaultTimeout(15000);
    p.on('pageerror', e => errs.push(e.message + ' ' + p.url() + ' ' + (e.stack || '').split('\n').slice(1, 3).join(' ')));
    require('./e2e-dialogs')(p);
    return p;
  };
  const shown = async p => { await p.waitForSelector('#note:not(.hide)'); await p.waitForTimeout(400); await p.keyboard.press('Escape'); };
  // A note made in the page with the app's own crypto; extra goes into the request as it is. Returns its owner link.
  const make = async (p, o) => {
    await p.goto(BASE + '/new');
    const url = await p.evaluate(async o => {
      const k = NHC.newKey(), a = NHC.newKey(), enc = !!o.encrypted, keys = await NHC.noteKeys(k, '', ''), vault = NHC.vault();
      const r = await NH.api('POST', '/api/notes', Object.assign({
        encrypted: enc, password: false, salt: '', content: await NHC.codec(enc, keys.aes).encode(Object.assign({ t: o.t, b: o.b }, o.type || {})), mode: 'read',
        admin: a, write: keys.write, owner_blob: vault ? await vault.seal({ t: o.t, k: k, a: a, p: '' }) : ''
      }, o.extra || {}));
      return NH.noteURL(r.token, { k: k, a: a });
    }, o);
    return new URL(url, BASE).href;
  };
  const open = async (p, u) => { await p.goto('about:blank'); await p.goto(u); await shown(p); };
  const api = (p, method, path, body) => p.evaluate(x => NHNote.api(x[0], x[1], x[2] || undefined), [method, path, body]);
  const entries = p => p.$$eval('#entry-list .entry .entry-body', x => x.map(y => y.textContent.trim()).join(' / '));
  const reader = u => { const x = new URL(u); return BASE + x.pathname + '#k=' + new URLSearchParams(x.hash.slice(1)).get('k'); };

  try {
    const p = await page();
    await p.goto(BASE + '/register'); const user = 'k' + Date.now().toString(36);
    await p.fill('#username', user); await p.fill('#password', 'katasandi-panjang'); await p.fill('#password2', 'katasandi-panjang');
    await p.click('#auth-form button[type=submit]'); await p.waitForURL(/dashboard/, { timeout: 30000 });

    // ---------- inbox off and on ----------
    const inboxed = await make(p, { t: 'Inbox', b: 'text', encrypted: true });
    const form = '[data-adv-form=inbox]', address = async () => ((await p.textContent(form + ' .hint')).match(/https?:\/\/\S+\/in\/[A-Za-z0-9]+/) || [''])[0];
    const flip = async on => {
      await open(p, inboxed); await p.click('#act-share'); await p.waitForSelector('#share-dlg[open]'); await p.click('#share-tabs [data-tab=expert]');
      await p.click('[data-adv=inbox]');
      if (on) await p.click(form + ' button[type=submit]');
      await p.waitForFunction(x => /\/in\//.test(document.querySelector(x[0]).textContent) === x[1], [form + ' .hint', on]);
      return address();
    };
    const post = (a, text) => fetch(a, { method: 'POST', body: text });
    const first = await flip(true); await post(first, 'before');
    await flip(false); await open(p, inboxed);
    ok('inbox off: its messages still open', await entries(p) === 'before', await entries(p));
    const second = await flip(true); await post(second, 'after'); await open(p, inboxed);
    ok('inbox on again: old and new messages open', second !== first && await entries(p) === 'before / after', await entries(p));

    // ---------- a type change keeps ticks, and says so when readable copies would stay ----------
    const list = await make(p, { t: 'List', b: '- [ ] milk\n- [ ] eggs', extra: { mode: 'check' } });
    await open(p, list); const copy = await api(p, 'POST', '/freeze');
    const q = await page(); await open(q, reader(list)); await q.locator('#n-view input[type=checkbox]').nth(1).click(); await q.waitForTimeout(500);
    const change = async () => {
      await open(p, list); await p.click('#act-share'); await p.waitForSelector('#share-dlg[open]'); await p.click('#kind-switch');
    };
    await change(); await p.waitForSelector('.toast:has-text("fixed copies")');
    ok('encrypting is refused while a readable copy exists', true);
    await p.evaluate(async t => { await NH.api('DELETE', '/api/n/' + t, undefined, { 'X-Admin': NHNote.admin(), 'X-Write': NHNote.keys().write }); }, copy.token);
    await change(); await p.waitForSelector('.toast:has-text("encrypted now")'); await p.waitForTimeout(1200);
    await open(q, reader(list));
    const ticks = await q.$$eval('#n-view input[type=checkbox]', x => x.map(y => y.checked).join());
    ok('the ticks came along', ticks === 'false,true', ticks);

    // ---------- export and import ----------
    const chat = await make(p, { t: 'Chat', b: '- [ ] one\n- [ ] two', encrypted: true, extra: { mode: 'append' } });
    await open(p, chat); await p.evaluate(() => NHNote.addEntry('Ani', 'my reply')); await api(p, 'POST', '/checks', { index: 0, checked: true });
    await make(p, { t: 'Page', b: '<h1>hi</h1>', encrypted: true, type: { y: 'web' } });
    await p.goto(BASE + '/dashboard'); await p.waitForSelector('#mine .note-row');
    const [dl] = await Promise.all([p.waitForEvent('download'), p.click('#export-btn')]);
    const path = await dl.path(), data = JSON.parse(fs.readFileSync(path, 'utf8')), row = data.notes.find(n => n.title === 'Chat');
    ok('export: ticks and replies', row.body === '- [x] one\n- [ ] two' && row.replies.length === 1 && row.replies[0].name === 'Ani' && row.replies[0].text === 'my reply', JSON.stringify(row));
    const before = await p.evaluate(() => NH.myNotes().then(l => l.length));
    data.notes = data.notes.filter(n => n.title === 'Chat' || n.title === 'Page');
    await p.setInputFiles('#import-file', { name: 'x.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(data)) });
    await p.waitForSelector('.toast:has-text("imported")'); await p.waitForTimeout(1500); await p.waitForSelector('#mine .note-row');
    const got = await p.evaluate(async () => {
      const vault = NHC.vault(), out = [];
      for (const n of await NH.myNotes()) {
        const v = await vault.open(n.blob).catch(() => null);
        if (!v || !n.encrypted) continue;
        const keys = await NHC.noteKeys(v.k, '', ''), d = await NH.api('POST', '/api/n/' + n.token + '/open', { poll: true }, { 'X-Admin': v.a, 'X-Write': keys.write });
        out.push(await NHC.codec(true, keys.aes).decode(d.content));
      }
      return out;
    });
    const chats = got.filter(n => n.t === 'Chat' && /my reply/.test(n.b)), pages = got.filter(n => n.t === 'Page' && n.y === 'web');
    ok('import: ticks, the reply under the text, and the web type', got.length >= before - 1 && chats.length === 1 && /^- \[x\] one[\s\S]*\*\*Ani\*\*[\s\S]*my reply/.test(chats[0].b) && pages.length === 2, JSON.stringify(got.map(n => [n.t, n.y])));

    // ---------- the copies have the limits of the note ----------
    const short = await make(p, { t: 'Short', b: 'text', encrypted: true, extra: { expires_in: 86400, content_warning: 'sensitive', warning_reason: 'why' } });
    await p.goto('about:blank'); await p.goto(short); await p.waitForFunction(() => window.NHNote && (NHNote.meta() || {}).expires);
    const go = p.locator('#state .btn.primary'); if (await go.count() && await go.first().isVisible()) await go.first().click();
    await shown(p);
    await p.click('#more-menu > button, #more-menu > summary'); await p.click('[data-act=duplicate]'); await p.waitForURL(u => !u.href.includes(new URL(short).pathname));
    await p.waitForFunction(() => window.NHNote && NHNote.meta());
    const m = await p.evaluate(() => { const x = NHNote.meta(); return [x.expires - x.created, x.content_warning, x.warning_reason]; });
    ok('Duplicate keeps the lifetime and the content warning', Math.abs(m[0] - 86400) < 5 && m[1] === 'sensitive' && m[2] === 'why', JSON.stringify(m));

    // With a password and a view limit: the copy asks for the same password and has the same limit.
    await p.goto(BASE + '/new'); await p.fill('#title', 'Closed'); await p.fill('.ed-src', 'secret text');
    const closed = await p.evaluate(async () => {
      const k = NHC.newKey(), a = NHC.newKey(), salt = NHC.newSalt(), keys = await NHC.noteKeys(k, 'pw-one', salt);
      const r = await NH.api('POST', '/api/notes', { encrypted: true, password: true, salt: salt, content: await NHC.codec(true, keys.aes).encode({ t: 'Closed', b: 'secret text' }), mode: 'read', max_views: 3, admin: a, write: keys.write, owner_blob: '' });
      return NH.noteURL(r.token, { k: k, a: a });
    });
    await p.goto('about:blank'); await p.goto(new URL(closed, BASE).href); await p.fill('.pw-form input', 'pw-one'); await p.click('.pw-form button'); await shown(p);
    await p.click('#more-menu > button, #more-menu > summary'); await p.click('[data-act=duplicate]');
    await p.waitForURL(u => !u.href.includes(new URL(closed, BASE).pathname)); await shown(p);
    const twin = await p.evaluate(() => { const x = NHNote.meta(); return [x.password, x.max_views, NHNote.body()]; });
    ok('Duplicate keeps the password and the view limit', twin.join() === 'true,3,secret text', twin.join());

    // ---------- encrypting a note that has copies: refused, and the reason is above the open dialog ----------
    const copied = await make(p, { t: 'Copied', b: 'text', encrypted: false });
    await open(p, copied); await api(p, 'POST', '/freeze'); await p.click('#act-share'); await p.waitForSelector('#share-dlg[open]'); await p.click('#kind-switch');
    if (await p.waitForSelector('.confirm-pop .btn.danger, .confirm-pop .btn.primary', { timeout: 1500 }).catch(() => null)) await p.click('.confirm-pop .btn.danger, .confirm-pop .btn.primary');
    await p.waitForSelector('.toast.err');
    ok('a basic note with copies is not encrypted, and the message is on top of the dialog',
      await p.evaluate(() => !NHNote.meta().encrypted && document.getElementById('share-dlg').open && document.getElementById('toasts').matches(':popover-open')), await p.textContent('.toast.err'));

    // ---------- "Open it if I'm away" on a note that ends first ----------
    const away = await make(p, { t: 'Away', b: 'text', encrypted: true, extra: { expires_in: 86404 } });
    // Allowed when it is set; each visit of the owner moves the opening time, by now past the end.
    await open(p, away); await api(p, 'POST', '/config', { dms_days: 1 }); await p.waitForTimeout(5000); await open(p, away);
    ok('the owner is told that the note ends before it opens', /is deleted .* before/.test(await p.textContent('#banner')), await p.textContent('#banner'));

    // ---------- the session ends while a note is written ----------
    await p.goto(BASE + '/new'); await p.fill('#title', 'Alone'); await p.fill('.ed-src', 'written while signed in');
    await p.context().clearCookies(); await p.click('#create'); await p.waitForURL(/#k=/);
    ok('a note saved after the session ended is kept on this device', await p.evaluate(() => NH.recent.all().some(x => x.t === 'Alone' && x.k && x.a)));
  } catch (e) { R.push('FAIL | FATAL | ' + e.message.split('\n').slice(0, 6).join(' | ')); }
  console.log(R.join('\n')); console.log('errors:', errs); await b.close();
  process.exit(R.some(r => r.startsWith('FAIL')) || errs.length ? 1 : 0);
})();

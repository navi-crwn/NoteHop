// Browser checks for what an administrator does to a note while people write in it and one of them has no connection:
// the inbox is blocked, the note is signed, the note is taken down. Starts a server of its own, one that has a hub:
//   NOTEHOP_BIN=./notehop NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-moderate.js     (it uses the port after that)
const { chromium } = require('playwright');
const net = require('net'), fs = require('fs'), os = require('os'), path = require('path'), crypto = require('crypto'), { spawn } = require('child_process');
const PORT = +new URL(process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').port + 1, BASE = 'http://127.0.0.1:' + PORT, SECRET = crypto.randomBytes(32).toString('hex');
const R = [], errs = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));
const wait = ms => new Promise(r => setTimeout(r, ms));

// A line to the server. cut(): every connection is closed and new ones are refused. silent(): they stay open and nothing
// gets through, as on a train. only: 'live' does that to the WebSocket alone.
async function line() {
  const to = new URL(BASE), pairs = new Set(); let mode = 'on', only = '';
  const hit = p => mode !== 'on' && (!only || p.live);
  const srv = net.createServer(c => {
    if (mode === 'cut' && !only) return c.destroy();
    const u = net.connect(+to.port || 80, to.hostname), p = { live: false, end() { c.destroy(); u.destroy(); pairs.delete(p); } };
    pairs.add(p);
    c.on('data', d => { if (/^GET \S+\/live HTTP/.test(d.toString('latin1', 0, 400))) p.live = true; if (!hit(p)) u.write(d); else if (mode === 'cut') p.end(); });
    u.on('data', d => { if (!hit(p)) c.write(d); });
    [c, u].forEach(s => { s.on('error', p.end); s.on('close', p.end); });
  });
  await new Promise(r => srv.listen(0, '127.0.0.1', r));
  const drop = () => [...pairs].filter(p => !only || p.live).forEach(p => p.end());
  return {
    url: u => u.replace(BASE, 'http://127.0.0.1:' + srv.address().port),
    cut(o) { mode = 'cut'; only = o || ''; drop(); }, silent(o) { mode = 'silent'; only = o || ''; },
    back() { if (mode === 'silent') drop(); mode = 'on'; only = ''; },
  };
}

// A signed call, as the hub makes it.
async function hub(method, p, data) {
  const body = data ? JSON.stringify(data) : '', ts = String(Math.floor(Date.now() / 1000)), nonce = crypto.randomBytes(16).toString('base64url');
  const base = ['hop1', 'imperium', ts, nonce, method, p, crypto.createHash('sha256').update(body).digest('hex')].join('|');
  const r = await fetch(BASE + p, { method, body: body || undefined, headers: { 'X-HOP-App': 'imperium', 'X-HOP-Timestamp': ts, 'X-HOP-Nonce': nonce, 'X-HOP-Actor': 'admin',
    'X-HOP-Signature': crypto.createHmac('sha256', SECRET).update(base).digest('base64url') } });
  return (await r.json()).data;
}

(async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'nh-moderate-'));
  const srv = spawn(path.resolve(process.env.NOTEHOP_BIN || './notehop'), ['-addr', '127.0.0.1:' + PORT, '-db', path.join(dir, 't.db')], { stdio: 'ignore',
    env: { ...process.env, NOTEHOP_GITHUB: '-', NOTEHOP_BASE_URL: BASE, NOTEHOP_SSO_URL: 'http://127.0.0.1:1', NOTEHOP_SSO_SECRET: SECRET, NOTEHOP_HOP_CLIENTS: 'imperium' } });
  for (let i = 0; i < 50 && !(await fetch(BASE + '/healthz').then(r => r.ok, () => false)); i++) await wait(200);
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  const page = async () => {
    const c = await b.newContext({ locale: 'en-US' }); await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
    const p = await c.newPage(); p.on('pageerror', e => errs.push(e.message)); p.on('dialog', d => d.accept().catch(() => {})); return p;
  };
  const shown = p => p.waitForSelector('#note:not(.hide)');
  const api = (p, method, at, body) => p.evaluate(x => NHNote.api(x[0], x[1], x[2] || undefined).then(r => r || {}, e => ({ refused: e.status })), [method, at, body]);
  const type = async (p, text, key) => { await p.click('.ed-src'); await p.keyboard.press(key || 'Control+End'); await p.keyboard.type(text); };
  const read = async u => { const p = await page(); await p.goto(u); await shown(p); const r = await p.evaluate(() => ({ text: NHNote.body(), expires: NHNote.meta().expires })); await p.context().close(); return r; };
  const entries = p => p.$$eval('#entry-list .entry .entry-body', x => x.map(y => y.textContent.trim()).join(' / '));
  const once = (s, words) => words.every(w => s.split(w).length === 2);
  // Both editors and the server have the same text with every word once.
  const settled = async (name, u, people, words) => {
    let all = [], s = '';
    for (const end = Date.now() + 40000; Date.now() < end; await wait(800)) {
      all = await Promise.all(people.map(p => p.inputValue('.ed-src')));
      if (all.every(t => t === all[0]) && once(all[0], words) && (s = (await read(u)).text) === all[0]) break;
    }
    ok(name, all.every(t => t === s) && once(s, words), JSON.stringify(s));
  };

  try {
    // ---------- a note with an end date, an inbox and signatures; two people write in it ----------
    const p = await page(); await p.goto(BASE + '/new');
    const url = BASE + new URL(await p.evaluate(async () => {
      const k = NHC.newKey(), a = NHC.newKey(), keys = await NHC.noteKeys(k, '', '');
      const r = await NH.api('POST', '/api/notes', { encrypted: true, password: false, salt: '', content: await NHC.codec(true, keys.aes).encode({ t: 'Shared', b: 'one\ntwo' }), mode: 'edit', expires_in: 86400, admin: a, write: keys.write, owner_blob: '' });
      return NH.noteURL(r.token, { k: k, a: a });
    }), BASE).href.slice(BASE.length);
    const x = new URL(url), key = '#k=' + new URLSearchParams(x.hash.slice(1)).get('k'), reader = BASE + x.pathname + key;
    await p.goto(url); await shown(p); await api(p, 'POST', '/config', { sign_off: true });
    const switchOn = () => p.evaluate(async () => { const k = await NHC.inboxKeys(); try { return (await NHNote.api('POST', '/inbox', { pub: k.pub, priv: await NHNote.codec().encode({ jwk: k.jwk }) })).inbox; } catch (e) { return 'refused ' + e.status; } });
    const post = (at, text) => fetch(at, { method: 'POST', body: text }).then(r => r.status);
    const sign = who => who.evaluate(async () => (await NHNote.api('POST', '/signatures', { name: await NHNote.codec().encode({ n: 'Ana' }) })).snapshot);
    const inbox = await switchOn(); await post(inbox, 'before');
    const id = (await hub('GET', '/hop/content?type=note'))[0].id, act = action => hub('POST', `/hop/content/note/${id}/actions`, { action, reason: 'test' });
    const far = await line(), q = await page();
    await p.goto('about:blank'); await p.goto(url); await p.waitForSelector('.ed-src:visible');
    await q.goto(far.url(reader)); await q.waitForSelector('.ed-src:visible'); await wait(900);

    // ---------- one connection is cut; meanwhile the note is signed and its inbox is blocked ----------
    far.cut(); await type(q, ' Q1'); await type(p, 'P1 ', 'Control+Home'); await wait(6000);
    const early = await sign(p);
    await act('disable_inbox'); ok('a blocked inbox takes nothing in', await post(inbox, 'late') >= 400);
    await type(q, ' Q2'); await type(p, 'P2 ', 'Control+Home'); await wait(1500);
    far.back(); await settled('inbox blocked while a connection was cut: both texts are saved, once', reader, [p, q], ['P1', 'P2', 'Q1', 'Q2']);
    ok('its messages open for both', await entries(p) === 'before' && await entries(q) === 'before', await entries(p) + ' | ' + await entries(q));
    const no = await switchOn(); ok('the owner cannot switch it on', /^refused/.test(no), no);
    const late = await sign(q), first = await read(BASE + '/' + early + key), second = await read(BASE + '/' + late + key), end = (await read(reader)).expires;
    ok('the first signature keeps the text of that moment', first.text.includes('P1') && !/P2|Q1|Q2/.test(first.text), JSON.stringify(first.text));
    ok('the second one has the text of both', late !== early && once(second.text, ['P1', 'P2', 'Q1', 'Q2']), JSON.stringify(second.text));
    ok('both copies end with the note', end > 0 && first.expires === end && second.expires === end);

    // ---------- allowed again while the connection is cut ----------
    far.cut(); await type(q, ' Q3'); await act('allow_inbox'); const again = await switchOn(); await post(again, 'after'); await type(p, 'P3 ', 'Control+Home'); await wait(1500);
    far.back(); await settled('allowed again: both texts are saved, once', reader, [p, q], ['P2', 'P3', 'Q2', 'Q3']);
    await p.goto('about:blank'); await p.goto(url); await shown(p); await wait(300);
    ok('old and new messages open', await entries(p) === 'before / after', await entries(p));
    await p.waitForSelector('.ed-src:visible'); await wait(900);

    // ---------- taken down while the connection is cut ----------
    far.cut(); await type(q, ' Q4'); await type(p, 'P4 ', 'Control+Home'); await wait(300);
    const gone = await act('takedown'); ok('taken down with its signed copies', gone.deleted && gone.copies === 2, JSON.stringify(gone));
    far.back(); await wait(12000);
    const left = await Promise.all([x.pathname.slice(1), early, late].map(t => fetch(BASE + '/api/n/' + t + '/open', { method: 'POST', body: '{}', headers: { 'Content-Type': 'application/json' } }).then(r => r.status)));
    ok('nobody who comes back brings it back', left.every(s => s === 404 || s === 410) && !(await hub('GET', '/hop/content?type=note')).length, left.join());
    ok('what was typed is still in the editor to copy', (await q.inputValue('.ed-src')).includes('Q4') && (await p.inputValue('.ed-src')).includes('P4'), await q.textContent('.save-state, #save-state').catch(() => ''));
    ok('no script errors', !errs.length, errs.join(' / '));
  } catch (e) { R.push('FAIL | FATAL | ' + e.message.split('\n').slice(0, 6).join(' | ')); }
  console.log(R.join('\n')); await b.close(); srv.kill(); fs.rmSync(dir, { recursive: true, force: true });
  process.exit(R.some(r => r.startsWith('FAIL')) ? 1 : 0);
})();

// Browser checks for editing together with a connection that is really cut: three people write in one note, each through
// a line of their own that this script cuts, silences or gives back. Whatever was typed meanwhile must be saved, once.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-offline.js
const { chromium } = require('playwright');
const net = require('net');
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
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

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  const page = async (noLive) => {
    const c = await b.newContext({ locale: 'en-US' });
    await c.addInitScript(off => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} if (off) delete window.WebSocket; }, noLive);
    const p = await c.newPage(); p.on('pageerror', e => errs.push(e.message)); p.on('dialog', d => d.accept().catch(() => {}));
    return p;
  };
  const make = async text => {
    const p = await page(); await p.goto(BASE + '/new'); await p.fill('.ed-src', text);
    await p.evaluate(() => { const i = document.querySelector('input[name=mode][value=edit]'); i.checked = true; i.dispatchEvent(new Event('change', { bubbles: true })); });
    await p.click('#create'); await p.waitForURL(/#k=/); await wait(500);
    const u = p.url(); await p.context().close(); return u;
  };
  const join = async (u, l) => { const p = await page(); await p.goto(l.url(u)); await p.waitForSelector('.ed-src:visible'); await wait(900); return p; };
  const type = async (p, text, key) => { await p.click('.ed-src'); await p.keyboard.press(key || 'Control+End'); await p.keyboard.type(text); };
  const stored = async u => { const p = await page(true); await p.goto(u); await p.waitForSelector('#note:not(.hide)'); await wait(200); const t = await p.evaluate(() => NHNote.body()); await p.context().close(); return t; };
  const settled = async (name, u, people, words) => {
    let s = '', all = [];
    for (const end = Date.now() + 40000; Date.now() < end; await wait(800)) {
      all = await Promise.all(people.map(p => p.inputValue('.ed-src')));
      if (all.every(t => t === all[0]) && words.every(w => all[0].includes(w)) && (s = await stored(u)) === all[0]) break;
    }
    s = await stored(u);
    ok(name, all.every(t => t === s) && words.every(w => s.split(w).length === 2), JSON.stringify(s) + (all.every(t => t === s) ? '' : ' shown: ' + JSON.stringify(all)));
  };
  const scene = async (name, f) => { try { await f(); } catch (e) { ok(name + ': could not run', false, e.message.split('\n')[0]); } for (const c of b.contexts()) await c.close(); };
  const TEXT = 'first line\nsecond line\nthird line';

  for (const [how, what] of [['cut', 'cut'], ['silent', 'silent']]) for (const only of ['', 'live']) await scene(`line ${what} ${only}`, async () => {
    const la = await line(), lb = await line(), u = await make(TEXT), p = await join(u, la), q = await join(u, lb);
    lb[how](only); await type(q, ' Q1'); await type(p, 'P1 ', 'Control+Home'); await wait(6000); await type(q, ' Q2'); await type(p, 'P2 ', 'Control+Home'); await wait(2000);
    lb.back(); await settled(`${only ? 'live connection' : 'line'} of one person ${what}: both texts are saved`, u, [p, q], ['P1', 'P2', 'Q1', 'Q2']);
    await type(q, ' Q3'); await type(p, 'P3 ', 'Control+Home'); await settled('  and both write on', u, [p, q], ['P2', 'P3', 'Q2', 'Q3']);
  });
  await scene('three people', async () => {
    const l = [await line(), await line(), await line()], u = await make(TEXT), w = []; for (const x of l) w.push(await join(u, x));
    l[1].cut(); l[2].cut('live'); await type(w[0], 'P1 ', 'Control+Home'); await type(w[1], ' Q1'); await type(w[2], ' R1'); await wait(6000);
    await type(w[0], 'P2 ', 'Control+Home'); await type(w[2], ' R2'); await wait(1500);
    l[1].back(); await wait(1200); await type(w[1], ' Q2'); await wait(1200); l[2].back();
    await settled('three people, two lines cut, back one after the other', u, w, ['P1', 'P2', 'Q1', 'Q2', 'R1', 'R2']);
  });
  await scene('deletion', async () => {
    const la = await line(), lb = await line(), u = await make(TEXT), p = await join(u, la), q = await join(u, lb);
    lb.cut(); await q.evaluate(() => { const t = document.querySelector('.ed-src'); t.focus(); t.setSelectionRange(11, 23); }); await q.keyboard.press('Delete'); await type(p, ' P1'); await wait(3000);
    lb.back(); await settled('a line deleted without a connection stays deleted', u, [p, q], ['first', 'P1']);
    ok('  the line is gone', !(await stored(u)).includes('second'));
  });
  await scene('one person', async () => {
    const l = await line(), u = await make(TEXT), p = await join(u, l);
    l.cut(); await type(p, ' P1'); await wait(3000); ok('one person: the page says it is not saved', /not saved|couldn.t save/i.test(await p.textContent('#save-state')), await p.textContent('#save-state'));
    l.back(); await settled('one person: saved without another key', u, [p], ['P1']);
  });
  ok('no script errors', !errs.length, errs.join(' / '));
  await b.close(); console.log(R.join('\n')); process.exit(R.some(x => x.startsWith('FAIL')) ? 1 : 0);
})().catch(e => { console.log(R.join('\n')); console.error('FATAL', e.message); process.exit(1); });

// Browser check for /nearby: two devices behind one address find each
// other, connect over WebRTC, share the pad and send a file directly.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-nearby.js
const { chromium } = require('playwright');
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));
const errs = [];
async function page(b) {
  const p = await ((await b.newContext().then(async c => { await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} }); return c; }))).newPage();
  p.on('pageerror', e => errs.push(e.message));
  return p;
}

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  try {
    const x = await page(b), y = await page(b);
    let viaServer = '';
    x.on('websocket', ws => ws.on('framesent', f => { viaServer += String(f.payload); }));
    await x.goto(BASE + '/nearby#428613'); await y.goto(BASE + '/nearby#428613');
    const z = await page(b); await z.goto(BASE + '/nearby#999111'); // another code: must stay apart
    await x.waitForSelector('#nb-list .nearby-peer button:not([disabled])', { timeout: 20000 });
    await y.waitForSelector('#nb-list .nearby-peer button:not([disabled])', { timeout: 20000 });
    ok('peers connected directly', true);
    ok('other code stays separate', (await z.$$('#nb-list .nearby-peer')).length === 0 && (await x.$$('#nb-list .nearby-peer')).length === 1);
    await x.fill('#nb-pad', 'kode wifi: rahasia123');
    await y.waitForFunction(() => document.querySelector('#nb-pad').value === 'kode wifi: rahasia123', null, { timeout: 10000 });
    ok('pad: shared', true);
    const [chooser] = await Promise.all([x.waitForEvent('filechooser'), x.click('#nb-list .nearby-peer button')]);
    const data = Buffer.alloc(200 * 1024, 7);
    await chooser.setFiles({ name: 'foto.bin', mimeType: 'application/octet-stream', buffer: data });
    const a = await y.waitForSelector('#nb-files a[download]', { timeout: 20000 });
    const [dl] = await Promise.all([y.waitForEvent('download'), a.click()]);
    const size = require('fs').statSync(await dl.path()).size;
    ok('file: received intact size', size === data.length, String(size));
    ok('server never saw pad text', !viaServer.includes('rahasia123'));
    // a device that is there and never answers: said after a while, not "connecting" for ever
    await z.evaluate(() => { const w = new WebSocket(location.origin.replace('http', 'ws') + '/api/nearby?code=428613'); w.onopen = () => w.send(JSON.stringify({ t: 'hi', name: 'Mute', device: 'phone' })); window.mute = w; });
    const mute = x.locator('#nb-list .nearby-peer', { hasText: 'Mute' });
    await mute.waitFor({ timeout: 5000 });
    await mute.filter({ hasText: /directly \(another network/ }).waitFor({ timeout: 25000 });
    ok('a device that cannot be reached is said to be so', true);
  } catch (e) {
    ok('FATAL', false, e.message.split('\n').slice(0, 3).join(' | '));
  } finally {
    await b.close();
    console.log(R.join('\n'));
    console.log('errors:', errs);
    process.exit(R.some(r => r.startsWith('FAIL')) || errs.length ? 1 : 0);
  }
})();

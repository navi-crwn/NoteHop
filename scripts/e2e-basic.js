const { chromium } = require('playwright');
// My notes with the vault closed: basic notes work as always, encrypted ones are listed as locked and can be unlocked;
// the Vault lists only the encrypted ones; Edit takes over a basic note whose owner link nobody here has; Delete works
// from the row.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-basic.js
// (NOTEHOP_BROWSER=msedge uses the installed Edge instead of the bundled Chromium.)
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));
const guard = async (name, f) => { try { await f(); } catch (e) { ok(name + ': could not run', false, e.message.split('\n')[0]); } };

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});
  const c = await b.newContext({ viewport: { width: 1440, height: 900 } });
  await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
  const p = await c.newPage();
  require('./e2e-dialogs')(p);
  const errs = []; p.on('pageerror', e => errs.push(e.message));
  const user = 'bas' + Date.now().toString(36);
  let slug = 'basic-' + Date.now().toString(36);
  let oldAdmin = '';

  await guard('setup', async () => {
    await p.goto(BASE + '/register?lang=en'); await p.fill('#username', user); await p.fill('#password', 'basic-password-1'); await p.fill('#password2', 'basic-password-1');
    await p.click('form button[type=submit]'); await p.waitForURL(/\/dashboard/, { timeout: 30000 });
    // My notes leads to the same form as everywhere: private until another choice is made
    await p.click('.page-head a.btn.primary'); await p.waitForURL(/\/new$/);
    ok('a new note from My notes starts private', await p.$eval('input[name=kind][value=encrypted]', e => e.checked));
    await p.click('#opt-kind > summary'); await p.click('label:has(input[name=kind][value=basic])');
    await p.fill('#title', 'Shopping list'); await p.fill('.ed-src', 'Oat milk, coffee, lemons'); await p.fill('#slug', slug);
    await p.click('#create'); await p.waitForURL(/#.*a=/, { timeout: 30000, waitUntil: 'commit' }); await p.waitForTimeout(1200);
    oldAdmin = new URLSearchParams(p.url().split('#')[1]).get('a');
    // and an encrypted one
    await p.goto(BASE + '/new?lang=en'); await p.fill('#title', 'Secret plan'); await p.fill('.ed-src', 'hidden');
    await p.click('#create'); await p.waitForURL(/#k=/, { timeout: 30000, waitUntil: 'commit' }); await p.waitForTimeout(1200);
    ok('both notes were made', !!oldAdmin);
  });

  await guard('basic view, vault closed', async () => {
    // this browser knows nothing: no vault key, no remembered owner links
    await p.evaluate(() => { localStorage.removeItem('nh_vault'); localStorage.removeItem('nh_recent'); });
    await p.goto(BASE + '/dashboard?lang=en'); await p.waitForTimeout(1200);
    ok('the basic note is listed without the vault', (await p.locator('#mine .note-row', { hasText: 'Shopping list' }).count()) === 1);
    ok('the encrypted note is listed too, without its title', (await p.locator('#mine .note-row', { hasText: 'Secret plan' }).count()) === 0 && (await p.locator('#mine').innerText()).length > 0);
    ok('the page counts the locked note and offers Unlock', (await p.locator('#vault-state').isVisible()) && /1 private note is locked/i.test(await p.locator('#vault-state').innerText()) && /unlock/i.test(await p.locator('#vault-state').innerText()), await p.locator('#vault-state').innerText());
    await p.click('#groups [data-group=encrypted]');
    ok('Private shows only the encrypted note', (await p.locator('#mine .note-row').count()) === 1 && (await p.locator('#mine .note-row', { hasText: 'Shopping list' }).count()) === 0);
    await p.click('#groups [data-group=all]');
    ok('the row has Link, Edit and Delete', (await p.locator('#mine .note-row', { hasText: 'Shopping list' }).locator('button:has-text("Link"), button:has-text("Edit"), button[aria-label]').count()) >= 3);
    ok('no sideways scroll', await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  });

  await guard('edit takes the note over', async () => {
    await p.locator('#mine .note-row', { hasText: 'Shopping list' }).locator('button:has-text("Edit")').click(); // the shared dialog is answered yes by the suite helper
    await p.waitForURL(/#.*a=/, { timeout: 20000, waitUntil: 'commit' }); await p.waitForTimeout(1500);
    const newAdmin = new URLSearchParams(p.url().split('#')[1]).get('a');
    ok('Edit opened the note as its owner with a new owner link', !!newAdmin && newAdmin !== oldAdmin);
    ok('the editor is there', await p.locator('.ed-src, [data-editor]').first().isVisible());
    // the owner stays in the editor when the page has to load again: a new link name, another note type
    const inEditor = async () => { await p.waitForTimeout(2500); return p.locator('.ed-src').first().isVisible(); };
    slug += '-b';
    await p.click('#act-share'); await p.locator('.link-row button:has(use[href="#i-edit"])').first().click();
    await p.fill('.link-rename input', slug); await p.click('.link-rename button[type=submit]'); await p.waitForURL(new RegExp('/' + slug), { timeout: 10000, waitUntil: 'commit' });
    ok('after a new link name the editor is still open', await inEditor(), p.url().replace(/#.*/, ''));
    ok('the address does not keep the wish to edit', !/edit=/.test(p.url()));
    for (const to of ['encrypted', 'basic']) {
      await p.click('#act-share'); await p.click('#kind-switch'); await p.waitForTimeout(1500);
      ok('after changing the note to ' + to + ' the editor is still open', await inEditor() && (await p.evaluate(() => NHNote.encrypted())) === (to === 'encrypted'));
    }
    const st = await p.evaluate(async (a) => { const r = await fetch(location.pathname.replace(/^\//, '/api/n/'), { headers: { 'X-Admin': a } }); return (await r.json()).admin; }, newAdmin);
    const old = await p.evaluate(async (a) => { const r = await fetch(location.pathname.replace(/^\//, '/api/n/'), { headers: { 'X-Admin': a } }); return (await r.json()).admin; }, oldAdmin);
    ok('the new key is the owner key and the old owner link no longer is', st === true && old !== true, `new ${st} old ${old}`);
    await p.goto(BASE + '/dashboard?lang=en'); await p.waitForTimeout(1000);
    ok('afterwards this device has the owner link: Edit is a plain link', (await p.locator('#mine .note-row', { hasText: 'Shopping list' }).locator('a.btn:has-text("Edit")').count()) === 1);
  });

  await guard('phone', async () => {
    const pc = await b.newContext({ viewport: { width: 390, height: 844 }, storageState: await c.storageState() });
    const pp = await pc.newPage(); await pp.goto(BASE + '/dashboard?lang=de'); await pp.waitForTimeout(1200);
    ok('390px, German: no sideways scroll on the basic view', await pp.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await pc.close();
  });

  await guard('vault view', async () => {
    await p.goto(BASE + '/dashboard?lang=en'); await p.click('#shell-side a[href="/dashboard?view=vault"]'); await p.waitForURL(/view=vault/); await p.waitForTimeout(1200);
    ok('the Vault lists the encrypted note and not the basic one', (await p.locator('#mine .note-row', { hasText: 'Secret plan' }).count()) + (await p.locator('#mine .note-row', { hasText: 'Locked' }).count()) >= 1 && (await p.locator('#mine .note-row', { hasText: 'Shopping list' }).count()) === 0);
    ok('the vault state line is on this view', (await p.locator('#vault-state').count()) === 1);
    ok('the sidebar marks the Vault as the current page', (await p.locator('#shell-side a[aria-current=page][href="/dashboard?view=vault"]').count()) === 1);
  });

  await guard('delete', async () => {
    await p.goto(BASE + '/dashboard?lang=en'); await p.waitForTimeout(1000);
    await p.locator('#mine .note-row', { hasText: 'Shopping list' }).locator('button[aria-label]').last().click(); await p.waitForTimeout(1200);
    ok('Delete works from the row, without the vault', (await p.locator('#mine .note-row', { hasText: 'Shopping list' }).count()) === 0);
    await p.goto(BASE + '/about'); await p.waitForTimeout(800); // the note goes when the page with Undo is left
    const r = await p.goto(BASE + '/' + slug); ok('its link is gone', r.status() === 404 || r.status() === 410, String(r.status()));
    ok('no script errors', errs.length === 0, errs.join(' | '));
  });

  await b.close();
  console.log(R.join('\n'));
  const fails = R.filter(r => r.startsWith('FAIL')).length;
  console.log(`\n${R.length - fails} passed, ${fails} failed`);
  process.exit(fails ? 1 : 0);
})();

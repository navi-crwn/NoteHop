const { chromium } = require('playwright');
// Browser checks for the create page (/new): the starters, the settings bar
// under the editor (menus, the "More" drawer, its counter), web notes with the
// result beside the code, phones (icons and sheets), RTL and a real create.
// Start a server on an empty database, then:
//   NOTEHOP_URL=http://127.0.0.1:8090 node scripts/e2e-compose.js
const BASE = (process.env.NOTEHOP_URL || 'http://127.0.0.1:8090').replace(/\/$/, '');
const R = []; const ok = (n, c, i) => R.push((c ? 'PASS' : 'FAIL') + ' | ' + n + ' | ' + (i || ''));
const errs = [];

async function open(b, opts) {
  const c = await b.newContext(Object.assign({ viewport: { width: 1440, height: 900 } }, opts || {}));
  await c.addInitScript(() => { try { localStorage.setItem('nh_tour', '1'); } catch (e) {} });
  const p = await c.newPage();
  p.on('pageerror', e => errs.push(e.message));
  p.on('console', m => { if (m.type() === 'error' && !/^https:\/\/hel\.ink\//.test(m.location().url)) errs.push(m.text()); });
  require('./e2e-dialogs')(p);
  return p;
}
const isOpen = (p, id) => p.$eval('#' + id, d => d.open);
const val = (p, id) => p.$eval('#' + id + ' .pick-val', e => e.textContent.trim());

(async () => {
  const b = await chromium.launch(process.env.NOTEHOP_BROWSER ? { channel: process.env.NOTEHOP_BROWSER } : {});

  // ---------- desktop ----------
  const p = await open(b);
  await p.goto(BASE + '/new?lang=en'); await p.waitForTimeout(300);
  ok('one column: no side panel next to the editor', await p.evaluate(() => {
    const ed = document.querySelector('.editor-card').getBoundingClientRect();
    return ed.width >= document.getElementById('compose').getBoundingClientRect().width - 2 && !document.querySelector('aside.options');
  }));
  ok('bar shows the chosen options', await val(p, 'opt-who') === 'People with the link can: View only' && await val(p, 'opt-kind') === 'Who can read it: only people with the link' && await val(p, 'opt-password') === 'Password: none' && await val(p, 'opt-until') === 'Deleted automatically: never' && await val(p, 'opt-opens') === 'Can be opened: no limit',
    [await val(p, 'opt-who'), await val(p, 'opt-kind'), await val(p, 'opt-password'), await val(p, 'opt-until'), await val(p, 'opt-opens')].join('/'));
  ok('menus start closed', !(await isOpen(p, 'opt-who')) && !(await isOpen(p, 'adv')));

  await p.click('#opt-who > summary');
  ok('menu opens above the bar', await p.evaluate(() => {
    const pop = document.querySelector('#opt-who .pick-pop').getBoundingClientRect(), btn = document.querySelector('#opt-who > summary').getBoundingClientRect();
    return pop.height > 50 && pop.bottom <= btn.top;
  }));
  await p.waitForTimeout(150); await p.focus('#opt-password > summary'); await p.keyboard.press('Enter'); await p.waitForTimeout(150); // with a wide font the open menu lies over this button
  ok('only one menu open at a time', !(await isOpen(p, 'opt-who')) && await isOpen(p, 'opt-password'));
  await p.keyboard.press('Escape');
  ok('Escape closes the menu', !(await isOpen(p, 'opt-password')));

  await p.click('#opt-who > summary'); await p.click('label:has(input[name=mode][value=edit])');
  ok('a choice closes its menu and updates the button', !(await isOpen(p, 'opt-who')) && await val(p, 'opt-who') === 'People with the link can: Can write');
  ok('button icon follows the choice', await p.$eval('#opt-who .pick-ico use', u => u.getAttribute('href')) === '#i-edit');

  await p.click('#opt-password > summary'); await p.click('label:has(input[data-feature=password])');
  ok('password choice keeps the menu open for the password', await isOpen(p, 'opt-password') && await p.isVisible('#password'));
  await p.click('.title-input');
  ok('clicking outside closes the menu', !(await isOpen(p, 'opt-password')));
  await p.click('#opt-password > summary'); await p.click('label:has(input[data-feature=password])'); // password off again

  await p.click('#opt-until > summary'); await p.click('label:has(input[name=until][value=other])');
  ok('"Other…" asks for a duration', await isOpen(p, 'opt-until') && await p.isVisible('#expires'));
  await p.selectOption('#expires', '3600');
  ok('the button names the duration', await val(p, 'opt-until') === 'Deleted automatically: 1 hour', await val(p, 'opt-until'));
  await p.keyboard.press('Escape');

  ok('More has no counter yet', await p.$eval('#adv-count', e => e.classList.contains('hide')));
  await p.click('#adv-btn');
  ok('More opens a modal drawer at the side', await p.evaluate(() => {
    const d = document.querySelector('#adv').getBoundingClientRect();
    return Math.abs(d.right - innerWidth) < 2 && d.top < 2 && d.width >= 380 && document.querySelector('#adv').matches(':modal');
  }));
  await p.click('label:has([data-feature=signoff])'); // one setting on, so the counter shows it
  await p.click('#adv [data-close]');
  ok('drawer closes with its button, focus returns to More', !(await isOpen(p, 'adv')) && await p.evaluate(() => document.activeElement.id === 'adv-btn'));
  ok('More counts the settings that are on', await p.$eval('#adv-count', e => !e.classList.contains('hide') && e.textContent === '1'));
  await p.click('#adv-btn'); await p.waitForSelector('#adv[open]'); await p.mouse.click(200, 300);
  ok('clicking the dimmed page closes the drawer', !(await isOpen(p, 'adv')));

  // a starter sets the bar and says what it is
  await p.click('#start-more > summary');
  await p.click('[data-starter=secret]');
  ok('starter "Secret message" sets one view and encrypts', await val(p, 'opt-opens') === 'Can be opened: 1×' && await val(p, 'opt-kind') === 'Who can read it: only people with the link' && await val(p, 'opt-who') === 'People with the link can: View only');
  ok('starter description shown', /once/i.test(await p.textContent('[data-starter=secret] small')), await p.textContent('[data-starter=secret] small'));
  await p.click('#start-more > summary');
  await p.click('[data-starter=signoff]');
  ok('sign-off starter lights the counter, drawer stays shut', !(await isOpen(p, 'adv')) && await p.textContent('#adv-count') === '1');

  // web note: the result sits beside the code
  // (the format belongs to the editor menu; picking one lets go of the starter that was lit)
  ok('no Code or Web starter: one format picker', (await p.$$('[data-starter=code], [data-starter=web]')).length === 0);
  await p.click('.ed-type-btn'); await p.click('.ed-type-list [data-type="web"]'); await p.waitForTimeout(400);
  ok('choosing a format lets go of the lit starter', await p.$$eval('[data-starter][aria-pressed=true]', e => e.length) === 0 && !(await p.$eval('#start-more', e => e.classList.contains('is-set'))));
  ok('web note: result beside the code', await p.evaluate(() => {
    const src = document.querySelector('.ed-src').getBoundingClientRect(), run = document.querySelector('.wr-run').getBoundingClientRect();
    return run.left >= src.right - 2 && Math.abs(run.top - src.top) < 80;
  }));

  // a real note, with the options from the bar
  await p.click('[data-starter=note]');
  await p.fill('#title', 'Bar test'); await p.fill('.ed-src', 'hello from the bar');
  await p.click('#opt-kind > summary'); await p.click('label:has(input[name=kind][value=basic])'); await p.fill('#slug', 'bar-test-' + Date.now().toString(36));
  await p.click('#opt-who > summary'); await p.click('label:has(input[name=mode][value=append])');
  await p.click('#create'); await p.waitForURL(/#k=/, { timeout: 20000 }); await p.waitForSelector('#note:not(.hide)');
  ok('creates the note with the chosen options', /\/bar-test-/.test(p.url()), p.url().split('#')[0]);
  await p.context().close();

  // ---------- phone ----------
  const m = await open(b, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  await m.goto(BASE + '/new?lang=en'); await m.waitForTimeout(300);
  ok('phone: Create button fixed at the bottom', await m.evaluate(() => {
    const btn = document.getElementById('create'), r = btn.getBoundingClientRect();
    return getComputedStyle(btn).position === 'fixed' && r.bottom <= innerHeight && r.bottom > innerHeight - 48 && r.height >= 44;
  }));
  ok('phone: chips are finger-sized and say their value', await m.evaluate(() =>
    [...document.querySelectorAll('.pick > summary')].every(s => s.getBoundingClientRect().height >= 44) &&
    document.querySelector('#opt-who .pick-val').textContent.trim() === 'People with the link can: View only'));
  ok('phone: no sideways scroll', await m.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await m.tap('#opt-opens > summary'); await m.waitForTimeout(200);
  ok('phone: menu opens as a sheet', await m.evaluate(() => {
    const r = document.querySelector('#opt-opens .pick-pop').getBoundingClientRect();
    return Math.abs(r.bottom - innerHeight) < 2 && r.width >= innerWidth - 2 && !document.getElementById('scrim').hidden;
  }));
  await m.tap('label:has(input[name=opens][value="1"])'); await m.waitForTimeout(200);
  ok('phone: a choice closes the sheet', !(await isOpen(m, 'opt-opens')) && await m.$eval('#scrim', s => s.hidden));
  await m.tap('#adv-btn'); await m.waitForTimeout(200);
  ok('phone: More opens as a sheet too', await m.evaluate(() => {
    const r = document.querySelector('#adv').getBoundingClientRect(); return Math.abs(r.bottom - innerHeight) < 2 && r.width >= innerWidth - 2;
  }));
  await m.context().close();

  // ---------- RTL ----------
  const a = await open(b);
  await a.goto(BASE + '/new?lang=en'); await a.evaluate(() => { document.documentElement.dir = 'rtl'; }); await a.waitForTimeout(300);
  await a.click('#adv-btn');
  ok('RTL: drawer on the left', await a.evaluate(() => document.querySelector('#adv').getBoundingClientRect().left < 2));
  await a.keyboard.press('Escape');
  await a.click('#opt-who > summary');
  ok('RTL: menu lines up with its button', await a.evaluate(() => {
    const s = document.querySelector('#opt-who > summary').getBoundingClientRect(), pop = document.querySelector('#opt-who .pick-pop').getBoundingClientRect();
    return Math.abs(pop.right - s.right) < 2;
  }));
  await a.context().close();

  console.log(R.join('\n')); console.log('errors:', errs); await b.close();
  process.exit(R.some(x => x.startsWith('FAIL')) || errs.length ? 1 : 0);
})().catch(e => { console.log(R.join('\n')); console.error('FATAL', e.message.split('\n').slice(0, 16).join(' | ')); process.exit(1); });

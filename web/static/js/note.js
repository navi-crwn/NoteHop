// Note page: fetch metadata, unlock with the #k key (and password), then show
// the note in the mode this link allows: edit, read, append or check.
// Link fragment: #k=<note key>[&a=<admin token>]. Neither ever reaches the server
// as part of the URL; the admin token and the derived write proof travel in headers.
(function () {
  'use strict';
  var $ = NH.$, h = NH.h;
  var token = document.body.dataset.token;
  var frag = new URLSearchParams(location.hash.slice(1));
  var K = frag.get('k'), A = frag.get('a'), isNew = frag.get('new') === '1', wantsEdit = frag.get('edit') === '1';
  if (NH.closedToYou()) { location.replace('/login'); return; }
  if (isNew || wantsEdit) { // said once by the page that led here; never part of the address people copy
    frag.delete('new');
    frag.delete('edit');
    history.replaceState(null, '', location.pathname + location.search + '#' + frag.toString());
  }

  var S = {
    meta: null, keys: null, codec: null, password: '',
    version: 0, title: '', body: '', checks: {}, entries: [],
    mode: 'read', dirty: false, saving: false, pending: false, ready: false
  };
  var ed = null, saveTimer = null, dirtySince = 0, failures = 0;
  // The saved text the ticks (S.checks) belong to, and the ticks the editor has taken into its own text.
  S.base = ''; S.folded = {};
  // S.version is the newest saved version whose text is part of what this page shows. S.seen keeps the texts of the
  // versions it went through, so that two texts written apart can be put together from the last one both had.
  S.seen = [];
  function seen(v, t, b) {
    S.seen = S.seen.filter(function (x) { return x.v < v; });
    S.seen.push({ v: v, t: t, b: b });
    if (S.seen.length > 30 || (S.seen.length > 3 && S.seen.length * b.length > 4e6)) S.seen.splice(1, 1); // never the first
  }

  function headers() {
    var hd = {};
    if (A) hd['X-Admin'] = A;
    if (S.keys) hd['X-Write'] = S.keys.write;
    return hd;
  }
  function api(method, path, body) { return NH.api(method, '/api/n/' + encodeURIComponent(token) + path, body, headers()); }

  // ---------- state card (loading, errors, password, burn warning) ----------
  function showState(icon, title, text) {
    var box = $('#state');
    var kids = [NH.h('div.state-ico', NH.icon(icon)), h('h1', title)];
    if (text) kids.push(h('p.muted', text));
    Array.prototype.slice.call(arguments, 3).forEach(function (k) { if (k) kids.push(k); });
    box.replaceChildren.apply(box, kids);
    box.classList.remove('hide');
    $('#note').classList.add('hide');
  }
  function gone(msg) {
    showState('x', NH.t('note.cant_open'), msg, h('a.btn.primary', { href: '/' }, NH.icon('plus'), NH.t('error.write_new')));
  }

  function start() {
    if (!NHC.available) return gone(NH.t('js.no_webcrypto'));
    NH.api('GET', '/api/n/' + encodeURIComponent(token), undefined, A ? { 'X-Admin': A } : {}).then(function (meta) {
      S.meta = meta;
      if (K && !/^[A-Za-z0-9_-]{43}$/.test(K)) return gone(NH.t('note.bad_key'));
      if (meta.encrypted && !K) return gone(NH.t('note.no_key'));
      if (meta.content_warning && meta.content_warning !== 'none' && !meta.gate_passed) {
        return showContentWarningGate(meta);
      }
      return proceedAfterGate(meta);
    }, function (e) { gone(e.message); });
  }

  function proceedAfterGate(meta) {
    if (meta.open_at && !meta.admin) return capsule(meta.open_at);
    if (meta.password) return askPassword();
    return unlock('');
  }

  function showContentWarningGate(meta) {
    var isAdult = meta.content_warning === 'adult';
    var icon = isAdult ? 'shield' : 'alert';
    var title = isAdult ? NH.t('gate.adult_title') : NH.t('gate.sensitive_title');
    var text = isAdult ? NH.t('gate.adult_desc') : NH.t('gate.sensitive_desc');
    var badgeClass = isAdult ? 'pill.bad' : 'pill.warn';
    var badgeText = title;

    var kids = [];
    var badge = h('span.gate-badge.' + badgeClass, NH.icon(icon), badgeText);
    kids.push(badge);

    if (meta.warning_reason) {
      var noteBox = h('div.callout.gate-note',
        h('span.small.muted.gate-note-label', NH.t('gate.creator_note')),
        h('span', meta.warning_reason)
      );
      kids.push(noteBox);
    }

    var remember = h('label.gate-remember',
      h('input', { type: 'checkbox', id: 'gate-remember' }),
      NH.t('gate.remember_24h')
    );

    var backBtn = h('button.btn.ghost', { type: 'button' }, NH.t('gate.go_back'));
    backBtn.addEventListener('click', function () {
      if (history.length > 1) { history.back(); } else { location.href = '/'; }
    });

    var continueBtn = h('button.btn.primary', { type: 'button' }, isAdult ? NH.t('gate.continue_adult') : NH.t('gate.continue_sensitive'));
    continueBtn.addEventListener('click', function () {
      continueBtn.disabled = true;
      var rem = $('#gate-remember') && $('#gate-remember').checked;
      var body = new URLSearchParams();
      if (rem) body.set('remember', '1');
      fetch('/gate/' + encodeURIComponent(token), {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json' },
        body: body.toString()
      }).then(function (response) {
        if (!response.ok) throw new Error(NH.t('err.read_failed'));
        meta.gate_passed = true;
        proceedAfterGate(meta);
      }).catch(function (error) {
        continueBtn.disabled = false;
        var message = h('p', { role: 'alert' }, error.message || NH.t('err.read_failed'));
        $('#state').appendChild(message);
      });
    });

    var row = h('div.btn-row.center.gate-actions', backBtn, continueBtn);
    kids.push(remember, row);

    showState.apply(null, [icon, title, text].concat(kids));
  }

  // Time capsule: the server won't hand out the content before open_at, so
  // count down here and try again when the time comes.
  var capsuleTimer = null;
  function capsule(at) {
    clearInterval(capsuleTimer);
    var clock = h('p.countdown');
    var tick = function () {
      var left = at - Math.floor(Date.now() / 1000);
      if (left <= 0) {
        clearInterval(capsuleTimer);
        clock.textContent = NH.t('md.opening');
        // A few seconds of slack for clocks that disagree with the server.
        setTimeout(start, 3000);
        return;
      }
      var d = Math.floor(left / 86400), hh = Math.floor(left % 86400 / 3600), mm = Math.floor(left % 3600 / 60), ss = left % 60;
      var p2 = function (n) { return String(n).padStart(2, '0'); };
      clock.textContent = (d ? NH.t('note.days', { n: d }) + ' ' : '') + p2(hh) + ':' + p2(mm) + ':' + p2(ss);
    };
    tick();
    capsuleTimer = setInterval(tick, 1000);
    showState('clock', NH.t('note.capsule_title'), NH.t('note.capsule_text', { time: at }), clock);
  }

  function askPassword(errMsg) {
    var handoff = null;
    try { handoff = sessionStorage.getItem('nh_pw_' + token); sessionStorage.removeItem('nh_pw_' + token); } catch (x) {}
    if (handoff && !errMsg) return unlock(handoff).catch(function () { askPassword(''); });
    var input = h('input', { type: 'password', placeholder: NH.t('note.pw_placeholder'), 'aria-label': NH.t('note.password_label'), autocomplete: 'off', required: true });
    var err = h('p.locked-err', errMsg || '');
    var btn = h('button.btn.primary', { type: 'submit' }, NH.icon('unlock'), NH.t('vault.open_btn'));
    var form = h('form.pw-form', input, btn);
    form.addEventListener('submit', function (e) {
      e.preventDefault();
      btn.disabled = true;
      err.textContent = NH.t('js.deriving');
      unlock(input.value).catch(function (x) {
        btn.disabled = false;
        err.textContent = x.status === 403 || x.name === 'OperationError' ? NH.t('err.bad_password') : x.message;
        input.select();
      });
    });
    // Be honest about what the lock is: on a basic note it keeps people out, but the server can still read the text.
    var plain = !S.meta.encrypted ? h('p.muted.small', NH.t('note.pw_basic')) : null;
    showState('lock', NH.t('note.pw_title'), NH.t('note.pw_text'), form, err, plain);
    input.focus();
  }

  // A basic note with a password: the password alone makes the proof (no note key, so the short link works too).
  function lockedBasic() { return !!S.meta.password && !S.meta.encrypted; }

  function unlock(pw) {
    return (lockedBasic() ? NHC.passwordKeys(pw, S.meta.salt) : K ? NHC.noteKeys(K, pw, S.meta.salt) : Promise.resolve(null)).then(function (keys) {
      S.keys = keys;
      S.password = pw;
      S.codec = NHC.codec(S.meta.encrypted, keys && keys.aes);
      if (S.meta.max_views > 0 && !S.meta.admin) return confirmBurn();
      return open(false);
    });
  }

  function confirmBurn() {
    var left = S.meta.max_views - S.meta.views;
    var btn = h('button.btn.primary.lg', { type: 'button' }, NH.icon('eye'), NH.t('note.open_now'));
    btn.addEventListener('click', function () {
      btn.disabled = true;
      // A wrong password only shows up here: burn notes can't be test-opened
      // first. The server refuses without counting a view, so ask again.
      open(false).catch(function (x) {
        if (x.status === 403 && S.meta.password) return askPassword(NH.t('err.bad_password'));
        gone(x.message);
      });
    });
    showState('flame', NH.t(left <= 1 ? 'note.burn_title_once' : 'note.burn_title_many'),
      left <= 1 ? NH.t('note.burn_text_once') : NH.t('note.burn_text_many', { n: left }), btn);
  }

  // ---------- loading content ----------
  // Until version 1.7.0 the inbox lost its key when it was switched off or on again, and with it the messages it had.
  // This browser may still have that key, in the copy sw.js keeps for reading offline: it is looked up before anything
  // is fetched (a fetch replaces the copy). It opens the messages here, and the owner's browser gives it back to the note.
  var deviceKeys = [], givenBack = {};
  function findDeviceKeys() {
    if (!window.caches) return Promise.resolve();
    return caches.open('nh-data').then(function (c) {
      return Promise.all(['/__open/', '/__meta/'].map(function (p) {
        return c.match(p + encodeURIComponent(token)).then(function (r) { return r ? r.json() : null; }).then(function (d) {
          if (d) deviceKeys = deviceKeys.concat(d.inbox_key || [], d.inbox_old || []);
        });
      }));
    }).catch(function () {});
  }
  function giveBack(sealed) {
    if (givenBack[sealed] || !S.meta.admin || S.meta.frozen || sealed === S.meta.inbox_key || (S.meta.inbox_old || []).indexOf(sealed) !== -1) return;
    givenBack[sealed] = true;
    S.codec.decode(sealed).then(function (o) { return api('POST', '/inbox/keys', { pub: NHC.inboxPub(o.jwk), priv: sealed }); }).catch(function () {});
  }
  function decode(data) {
    var used = {};
    return Promise.all([
      S.codec.decode(data.content),
      NHC.openEntries(S.codec, data, deviceKeys, function (sealed) { used[sealed] = true; })
    ]).then(function (r) { return { note: r[0], entries: r[1], keys: Object.keys(used) }; }, function () {
      var err = new Error(NH.t('note.key_mismatch'));
      err.status = 400;
      throw err;
    });
  }

  function open(poll) {
    return api('POST', '/open', poll ? { poll: true } : {}).then(function (data) {
      return decode(data).then(function (d) {
        var fresh = !S.ready;
        var bodyChanged = data.version !== S.version;
        var checksChanged = JSON.stringify(data.checks || {}) !== JSON.stringify(S.checks);
        var broken = function (l) { return l.filter(function (e) { return e.broken; }).length; };
        var entriesChanged = d.entries.length !== S.entries.length || broken(d.entries) !== broken(S.entries); // a key came back
        Object.assign(S.meta, data);
        delete S.meta.content; delete S.meta.entries; delete S.meta.checks;
        delete S.meta.votes; delete S.meta.burn_blocks; delete S.meta.signatures;
        S.checks = data.checks || {};
        S.entries = d.entries;
        d.keys.forEach(giveBack);
        var countsChanged = JSON.stringify(data.votes || {}) !== JSON.stringify(S.votes || {});
        S.votes = data.votes || {};
        S.burnBlocks = data.burn_blocks || {};
        S.signatures = data.signatures || [];
        var live = window.NHLive && NHLive.active();
        var apart = live && ed && data.version > S.version;
        if (apart) {
          // Saved by somebody the live room does not hear (a cut connection, an app). The tab that saves takes it in; it
          // waits a moment first, because the word that the room itself saved this may still be on its way.
          if (NHLive.leader()) setTimeout(function () { if (NHLive.leader() && data.version > S.version && !S.saving) takeIn(data.version, d.note); }, poll === 'now' ? 0 : 1500);
        } else if (live || fresh || !S.dirty) {
          if (data.version !== S.version) S.folded = {};
          S.base = d.note.b || '';
          S.version = data.version;
          seen(data.version, d.note.t || '', S.base);
        }
        if (!live && (fresh || !S.dirty)) {
          S.title = d.note.t || '';
          S.body = d.note.b || '';
        }
        // The type comes along unless this browser changed it and hasn't saved yet.
        if (fresh || !S.typeDirty) S.type = { y: d.note.y, l: d.note.l };
        if (fresh) {
          S.ready = true;
          setup(data.burned);
          // Served by the service worker from an earlier visit.
          if (data.offline) banner('clock', NH.t('note.offline_copy', { time: data.offline_saved }), 'info');
          return;
        }
        // The scheduled lock just passed: reload into read-only mode.
        if (S.meta.locked && !S.meta.admin && S.mode !== 'read' && !S.dirty) return location.reload();
        if ((bodyChanged || checksChanged || countsChanged) && !S.dirty) drawBody(!live);
        // While somebody writes, ticks from the others go into their text one by one (with several editors: by the one that saves).
        if (ed && data.version === S.version && (live ? NHLive.leader() : S.dirty)) foldTicks(S.checks);
        if (window.NHFeat) NHFeat.refresh();
        if (entriesChanged) drawEntries();
        drawMeta();
      });
    }, function (x) {
      if (x.status === 425 && !poll) return start();
      if (x.status === 403 && S.meta.password && !poll) throw x;
      if (poll) { if (x.status === 404) gone(NH.t('note.just_gone')); return; }
      gone(x.message);
    });
  }

  // ---------- page ----------
  // ---------- page chrome: status chips, phone dock ----------
  function chrome() {
    // The chips are the short form; a click shows the full sentence.
    var meta = $('#n-meta'), status = $('#n-status');
    function toggleStatus() {
      var open = status.classList.toggle('hide') === false;
      meta.setAttribute('aria-expanded', String(open));
    }
    meta.addEventListener('click', toggleStatus);
    meta.addEventListener('keydown', function (e) { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); toggleStatus(); } });

    // Each dock button presses the real control and is hidden when that one
    // is (not the owner, no live session, burned note…). Copy only shows up
    // when there is no Share, so the dock keeps four buttons at most.
    var dock = $('#note-dock'), more = $('#more-menu');
    // Submenus (View, Save to device): opening one closes the other; with a
    // mouse they open on hover too. A click inside must not close the menu.
    var subs = NH.$$('.menu-sub', more), hover = matchMedia('(hover: hover)');
    function openSub(d) { subs.forEach(function (x) { x.open = x === d; }); }
    subs.forEach(function (d) {
      var s = d.querySelector('summary');
      // With a mouse the hover has already opened it: a click keeps it open.
      s.addEventListener('click', function (e) { e.preventDefault(); e.stopPropagation(); openSub(d.open && !hover.matches ? null : d); });
      d.addEventListener('mouseenter', function () { if (hover.matches) openSub(d); });
    });
    new MutationObserver(function () { if (!more.classList.contains('open')) openSub(null); }).observe(more, { attributes: true, attributeFilter: ['class'] });
    function hidden(el) { return !el || !!el.closest('.hide'); }
    function sync() {
      NH.$$('button[data-for]', dock).forEach(function (b) {
        var id = b.dataset.for;
        b.hidden = id === 'act-copy' ? !hidden($('#act-share')) : id !== 'more-menu' && hidden($('#' + id));
      });
      dock.querySelector('.dot').hidden = hidden($('#live-unread'));
    }
    NH.$$('button[data-for]', dock).forEach(function (b) {
      b.addEventListener('click', function (e) {
        if (b.dataset.for !== 'more-menu') return $('#' + b.dataset.for).click();
        e.stopPropagation(); // the document click would close it again
        more.classList.toggle('open');
      });
    });
    new MutationObserver(sync).observe($('#note'), { subtree: true, attributes: true, attributeFilter: ['class'] });
    sync();
    dock.classList.remove('hide');
    document.body.classList.add('has-dock');
  }

  // Load this page again, in the editor.
  function reloadToEdit() {
    try { sessionStorage.setItem('nh_edit', token); } catch (x) {}
    location.reload();
  }

  function setup(burned) {
    var m = S.meta;
    S.mode = m.frozen ? 'read' : m.admin ? 'edit' : m.mode;
    if (m.locked && !m.admin) S.mode = 'read';
    if (!S.keys && S.mode !== 'read') S.mode = 'read';
    // The owner first sees the note as its readers do, with an Edit button (a note just made, an empty one and a
    // note everyone may edit still open in the editor). Edit reloads this page into the editor.
    var editNow = wantsEdit; // Edit in My notes leads straight to the editor
    try { editNow = editNow || sessionStorage.getItem('nh_edit') === token; sessionStorage.removeItem('nh_edit'); } catch (x) {}
    if (S.mode === 'edit' && m.admin && !isNew && !editNow && (S.body || '').trim() && /^(read|check|append)$/.test(m.mode)) {
      S.mode = m.mode;
      $('#act-edit').classList.remove('hide');
      $('#act-edit').addEventListener('click', reloadToEdit);
    }
    $('#state').classList.add('hide');
    $('#note').classList.remove('hide');

    if (burned) banner('flame', NH.t('note.burned'), 'warn');
    else if (m.frozen) banner('snow', NH.t('note.frozen_banner', { time: m.created }), 'info',
      m.admin && m.parent ? h('a', { href: NH.noteURL(m.parent, { k: K, a: A }) }, NH.t('note.open_original')) : null);
    else if (m.admin && NH.awayTooLate(m)) banner('clock', NH.awayTooLate(m), 'warn');
    else if (m.open_at && m.admin) banner('clock', NH.t('note.capsule_admin', { time: m.open_at }), 'info');
    else if (m.locked && !m.admin && m.mode !== 'read') banner('lock', NH.t('err.locked', { time: m.lock_at }), 'info');
    else if (!S.keys && m.mode !== 'read') banner('key', NH.t('note.no_key_banner'), 'info');

    NH.$$('[data-admin]').forEach(function (b) { b.classList.toggle('hide', !m.admin); });
    if (m.frozen) $('#act-freeze').classList.add('hide');
    $('#act-delete').classList.toggle('hide', !(m.admin || m.owned));
    if (m.owned) NH.markOwn();
    if (!m.encrypted) { var raw = $('#act-raw'); raw.href = '/raw/' + encodeURIComponent(token); raw.classList.remove('hide'); }
    if (burned) NH.$$('#n-actions .btn').forEach(function (b) { if (b.id !== 'act-copy') b.classList.add('hide'); });

    if (S.mode === 'edit') {
      $('#n-view').classList.add('hide');
      $('#n-edit').classList.remove('hide');
      // the title is edited in the field below; the heading stays for screen readers
      $('#n-title').classList.add('sr');
      var ti = $('#n-title-input');
      ti.classList.remove('hide');
      ed = NHEditor($('#n-edit [data-editor]'), {
        uploadTarget: function () { return { url: '/api/n/' + encodeURIComponent(token) + '/files', headers: headers() }; },
        onChange: edited, onSave: saveNow,
        onType: function () { S.typeDirty = true; typeChrome(); edited(); },
        onBurnKey: function (k) {
          if (!S.meta.encrypted) return Promise.reject(new Error(NH.t('rule.burn_block_e2e')));
          return api('POST', '/burns', k).then(function () { S.burnBlocks = S.burnBlocks || {}; S.burnBlocks[k.id] = { id: k.id, max_views: k.max_views, views: 0 }; });
        }
      });
      ti.addEventListener('input', edited);
    }
    drawBody(true);
    drawMeta();
    drawEntries();
    chrome();

    $('#act-copy').addEventListener('click', function () {
      var t = currentTitle(), b = NHMD.applyChecks(currentBody(), S.mode === 'edit' ? {} : S.checks);
      // Plain and Code copy just the text; a Document gets its title as a heading.
      NH.copy(noteType().y ? b : (t ? '# ' + t + '\n\n' : '') + b, NH.t('note.text_copied'));
    });
    // A QR code of the link this page was opened with, as people with the link get it: the note's key when it has
    // one, never the owner key (#a=), so scanning it gives the same rights as this link and no more.
    $('#act-qr').addEventListener('click', function () { showQR(shareURL(token), NH.modeInfo[S.mode].label); });
    $('#act-share').addEventListener('click', openShare);
    $('#act-freeze').addEventListener('click', freeze);
    $('#act-delete').addEventListener('click', removeNote);

    if (isNew && m.admin) { openShare(); }
    readyFns.forEach(function (fn) { fn(); });
    if (!(m.max_views > 0 && !m.admin) && !m.frozen && !burned) setInterval(poll, 12000);
  }

  function banner(icon, text, kind, extra) {
    var b = $('#banner');
    b.className = 'banner ' + (kind || '');
    b.replaceChildren(NH.icon(icon), h('span', text), extra || '');
  }

  function noteType() { return ed ? ed.fields() : (S.type || {}); }
  function currentTitle() { return ed ? $('#n-title-input').value.trim() : S.title; }
  function currentBody() { return ed ? ed.value : S.body; }

  // Markdown export only for Documents; the .txt download is always there.
  function typeChrome() { $('#act-export-md').classList.toggle('hide', !!noteType().y); }

  function drawBody(force) {
    typeChrome();
    var title = S.title || NH.t('common.untitled');
    document.title = title + ' · NoteHop';
    $('#n-title').textContent = title;
    if (S.mode === 'edit') {
      if (force && !S.dirty) {
        $('#n-title-input').value = S.title;
        // Checklist ticks made through "check" links are folded into the text;
        // the next save makes them part of the note and clears the overrides.
        ed.value = NHMD.applyChecks(S.body, S.checks);
        S.folded = Object.assign({}, S.checks);
      }
      if (force || !S.typeDirty) ed.setType(S.type, true);
      return;
    }
    if (S.type && S.type.y) { // Plain and Code: the text as typed
      $('#tpl-fields').classList.add('hide');
      NHMD.renderAs($('#n-view'), S.type, S.body);
      if (S.type.y === 'code') $('#n-view').appendChild(h('p.code-safe', NH.icon('shield'), NH.t('type.code_safe')));
      return;
    }
    var canCheck = S.mode === 'check' && !S.meta.frozen && !!S.keys;
    drawTemplate();
    var canWrite = !!S.keys && !S.meta.frozen && !S.meta.locked;
    NHMD.render($('#n-view'), S.body, { checks: S.checks, interactive: canCheck, onCheck: toggleCheck, copy: true,
      vars: S.vars, wiki: S.wiki ? function (t) { return S.wiki[t.toLowerCase()]; } : null,
      votes: S.votes, myVote: myVote, onVote: canWrite ? vote : null,
      burnBlocks: S.burnBlocks, onReveal: S.keys ? revealBurn : null });
  }

  // ---------- template fields ({{name}}) ----------
  // Readers fill the fields here; the values never leave this browser.
  S.vars = {};
  var tplTimer = null;
  function drawTemplate() {
    var names = NHMD.templateVars(S.body), box = $('#tpl-fields');
    $('#tpl').classList.toggle('hide', !names.length);
    if (!names.length || box.dataset.names === names.join('\u0000')) return;
    box.dataset.names = names.join('\u0000');
    box.replaceChildren.apply(box, names.map(function (n) {
      var input = h('input', { type: 'text', dir: 'auto', value: S.vars[n] || '', 'aria-label': n, placeholder: n });
      input.addEventListener('input', function () {
        S.vars[n] = input.value;
        clearTimeout(tplTimer);
        tplTimer = setTimeout(function () { drawBody(false); }, 120);
      });
      return h('label.tpl-field', h('span', n), input);
    }));
  }
  $('#tpl-copy').addEventListener('click', function () {
    NH.copy(NHMD.fillVars(NHMD.applyChecks(S.body, S.checks), S.vars, false), NH.t('tpl.copied'));
  });
  $('#tpl-clear').addEventListener('click', function () {
    S.vars = {};
    NH.$$('#tpl-fields input').forEach(function (i) { i.value = ''; });
    drawBody(false);
  });

  // ---------- wiki links ([[Title]]) ----------
  // Titles come from the reader's own vault, decrypted here, so [[links]]
  // only resolve for the account that owns the notes.
  function loadWiki() {
    var vault = NHC.vault();
    if (!vault) return;
    NH.myNotes().then(function (notes) {
      return Promise.all(notes.map(function (n) {
        return n.blob ? vault.open(n.blob).then(function (v) { return { n: n, v: v }; }, function () { return null; }) : null;
      }));
    }).then(function (rows) {
      var map = {};
      rows.forEach(function (r) { if (r && r.v.t && r.v.k) map[r.v.t.toLowerCase()] = NH.noteURL(r.n.token, { k: r.v.k, a: r.v.a }); });
      S.wiki = map;
      if (S.ready && S.mode !== 'edit' && /\[\[/.test(S.body)) drawBody(false);
    }, function () {});
  }

  // ---------- polls and self-destructing blocks ----------
  function voteKey(poll) { return 'nh_vote_' + token + '_' + poll; }
  function myVote(poll) { var v = NH.store.get(voteKey(poll), -1); return typeof v === 'number' ? v : -1; }
  // A random id per browser: the server remembers each voter's choice, so a
  // vote can be moved or taken back but not counted twice.
  function voter() {
    var v = NH.store.get('nh_voter', '');
    if (!/^[A-Za-z0-9_-]{16,64}$/.test(v)) { v = NHC.newKey(); NH.store.set('nh_voter', v); }
    return v;
  }
  function vote(poll, option) {
    api('POST', '/votes', { poll: poll, option: option, voter: voter() }).then(function (r) {
      S.votes = r.votes;
      NH.store.set(voteKey(poll), option);
      drawBody(false);
    }, function (x) { NH.toast(x.message, 'err'); });
  }
  function revealBurn(id) {
    return api('POST', '/burns/' + encodeURIComponent(id) + '/reveal').then(function (r) {
      if (S.burnBlocks && S.burnBlocks[id]) S.burnBlocks[id].views = S.burnBlocks[id].max_views - r.left;
      return r;
    });
  }

  function toggleCheck(i, checked, input) {
    api('POST', '/checks', { index: i, checked: checked }).then(function (r) {
      S.checks = r.checks;
    }, function (x) {
      input.checked = !checked;
      input.closest('li') && input.closest('li').classList.toggle('done', !checked);
      NH.toast(x.message, 'err');
    });
  }

  function pill(icon, text, cls) { return h('span.pill' + (cls ? '.' + cls : ''), NH.icon(icon), text); }
  function drawMeta() {
    var m = S.meta, box = $('#n-meta'), kids = [];
    // One plain sentence first: who can open it, and what you can do here.
    $('#n-status').replaceChildren(NH.icon(m.encrypted ? 'lock' : 'globe'), ' ' + NH.t(m.encrypted ? 'status.private' : 'status.public') + ' ' +
      NH.t(m.admin ? 'status.owner' : 'status.' + S.mode));
    if (m.admin) kids.push(pill('key', NH.t('pill.admin'), 'acc'));
    else kids.push(pill(NH.modeInfo[S.mode].icon, NH.modeInfo[S.mode].label));
    kids.push(m.encrypted ? pill('shield', NH.t('pill.encrypted'), 'ok') : pill('eye', NH.t('pill.public'), 'warn'));
    if (m.password) kids.push(pill('lock', NH.t('pill.password')));
    if (m.frozen) kids.push(pill('snow', NH.t('pill.frozen')));
    if (m.expires) kids.push(pill('clock', NH.t('pill.disappears', { ago: NH.ago(m.expires) }), 'warn'));
    if (m.max_views) kids.push(pill('flame', NH.t('pill.opened', { n: m.views, max: m.max_views }), 'bad'));
    if (m.open_at) kids.push(pill('clock', NH.t('pill.opens', { ago: NH.ago(m.open_at) }), 'warn'));
    if (m.lock_at) kids.push(m.locked ? pill('lock', NH.t('pill.locked')) : pill('clock', NH.t('pill.locks', { ago: NH.ago(m.lock_at) }), 'warn'));
    if (m.reset) kids.push(pill('history', NH.t('pill.resets', { every: NH.t('reset.' + m.reset) })));
    if (m.ip_limited) kids.push(pill('shield', NH.t('pill.ip')));
    if (m.admin && m.last_open) kids.push(pill('eye', NH.t('pill.last_open', { n: m.views, ago: NH.ago(m.last_open) })));
    $('#n-changed').textContent = NH.t('pill.changed', { ago: NH.ago(m.updated) });
    box.replaceChildren.apply(box, kids);
  }

  // ---------- editing ----------
  function setSave(text, cls) {
    var s = $('#save-state');
    s.textContent = text;
    s.className = 'save-state ' + (cls || '');
  }
  function edited() {
    // Live: changes travel to the others and one of them saves for all. Until it says it has saved this very text
    // (savedBy), this tab counts as not saved, and after a few seconds it saves by itself.
    var follow = window.NHLive && NHLive.edited() === 'follower' && !S.typeDirty, t = Date.now();
    S.follow = follow;
    if (!S.dirty || !dirtySince) dirtySince = t;
    S.dirty = true;
    setSave(NH.t('save.unsaved'));
    clearTimeout(saveTimer);
    // After a short pause, or while writing on without one, after a longer time.
    saveTimer = setTimeout(save, Math.max(0, Math.min(follow ? 4000 : 1200, dirtySince + (follow ? 12000 : 8000) - t)));
  }
  function saveNow() { clearTimeout(saveTimer); save(); }
  function clean() { S.dirty = false; dirtySince = 0; clearTimeout(saveTimer); }

  // A short mark of a text, to tell whether two tabs mean the same one.
  function mark(t, b, f) {
    return crypto.subtle.digest('SHA-256', new TextEncoder().encode(JSON.stringify([t, b, f.y || '', f.l || '']))).then(function (h) { return NHC.b64u(new Uint8Array(h)); });
  }
  // Another tab of the live room saved: o = {v: version, m: mark, f: type}.
  function savedBy(o) {
    if (!ed || !o || !(o.v > 0)) return;
    if (o.v > S.version) { S.version = o.v; S.folded = {}; } // its text came from the document this tab shares
    if (o.f && !S.typeDirty && JSON.stringify(ed.fields()) !== JSON.stringify(o.f)) { S.type = o.f; ed.setType(S.type, true); typeChrome(); }
    var t = currentTitle(), b = ed.value;
    mark(t, b, ed.fields()).then(function (m) {
      if (m !== o.m || S.saving || currentTitle() !== t || ed.value !== b) return; // not this text: its own save is still to come
      clean();
      S.title = t; S.body = S.base = b; S.checks = {}; S.typeDirty = false;
      if (o.v === S.version) seen(o.v, t, b);
      S.meta.updated = Math.floor(Date.now() / 1000);
      setSave(NH.t('live.saved_by_leader'), 'ok');
      drawMeta();
    });
  }

  // Put another text in the editor, with the caret where it was in the words.
  function putText(t, b) {
    var ti = $('#n-title-input'), ta = ed.textarea, old = ta.value, on = document.activeElement === ta, s = ta.selectionStart, e = ta.selectionEnd, top = ta.scrollTop;
    if (ti.value !== t) ti.value = t;
    if (ed.value === b) return;
    ed.value = b;
    if (ed.type !== 'web' && on) ta.setSelectionRange(NHMerge.caret(old, b, s), NHMerge.caret(old, b, e));
    ta.scrollTop = top;
  }
  // The title is one short line: the side that changed it wins, and this tab when both did.
  function mergeTitle(base, mine, theirs) { return base !== null && mine === base ? theirs : mine || theirs; }
  // The last saved text this tab went through, up to version v: { v, t, b }, or null.
  function known(v) {
    var from = null;
    S.seen.forEach(function (x) { if (x.v <= v) from = x; });
    return from;
  }
  // A saved version that is not part of this tab's text yet: put the two together. Nothing anybody wrote is dropped.
  // In a live room only the tab that saves does this. If several did, the same words would be in the shared text twice.
  function takeIn(v, note) {
    var t = note.t || '', b = note.b || '', from = known(S.version), mineT = $('#n-title-input').value;
    var title = mergeTitle(from ? from.t : null, mineT, t), body = NHMerge.merge(from ? from.b : null, ed.value, b);
    S.version = v; S.base = b; S.folded = {};
    seen(v, t, b);
    if (body === ed.value && title === mineT) return;
    putText(title, body);
    edited();
  }
  // Joining a live room whose text has saved version v in it: what was written here and not saved goes into it. What
  // this tab saved by itself meanwhile is on the server, and the tab that saves takes it from there (live.js tells it).
  function joined(v, title, body) {
    var from;
    if (!(v > 0)) from = S.seen[0]; // a page from before the update does neither say its version nor take anything in
    else if (S.version > v) {
      from = S.seen[S.seen.length - 1];
      S.seen = S.seen.filter(function (x) { return x.v <= v; });
      S.version = v;
    } else {
      from = known(v);
      if (v > S.version) { S.version = v; S.folded = {}; }
    }
    if ($('#banner').classList.contains('conflict')) $('#banner').className = 'banner hide';
    putText(mergeTitle(from ? from.t : null, $('#n-title-input').value, title), NHMerge.merge(from ? from.b : null, ed.value, body));
  }

  // Ticks that others set on the saved text go into the text being written here.
  function foldTicks(checks) {
    var fresh = {}, some = false;
    Object.keys(checks || {}).forEach(function (i) { if (checks[i] !== S.folded[i]) { fresh[i] = checks[i]; some = true; } });
    if (!some) return;
    S.folded = Object.assign({}, checks);
    var cur = ed.value, next = NHMD.foldChecks(S.base, cur, fresh);
    if (next === cur) return;
    var ta = ed.textarea, s = ta.selectionStart, e = ta.selectionEnd, top = ta.scrollTop, on = document.activeElement === ta;
    ed.value = next; // same length: a tick is one character
    if (on) ta.setSelectionRange(s, e);
    ta.scrollTop = top;
    edited();
  }

  function save(force) {
    if (S.saving) { S.pending = true; return; }
    if (!S.dirty && !force) return;
    clearTimeout(saveTimer);
    S.saving = true;
    setSave(NH.t('save.saving'));
    var t = currentTitle(), b = ed.value, vault = NHC.vault(), folded = Object.assign({}, S.folded);
    if (!S.meta.encrypted && !S.keyWarned && NH.leaksKeys(t + '\n' + b)) { S.keyWarned = true; NH.toast(NH.t('warn.public_keys'), 'err'); }
    var ownerBlob = S.meta.owned && S.meta.admin && vault ? vault.seal({ t: t, k: K, a: A, p: S.password }) : null;
    var typeNow = ed.fields();
    Promise.all([S.codec.encode(Object.assign({ t: t, b: b }, typeNow)), ownerBlob]).then(function (r) {
      var body = { content: r[0], version: S.version, checks: folded };
      if (r[1]) body.owner_blob = r[1];
      return api('PUT', '', body);
    }).then(function (res) {
      S.version = res.version;
      failures = 0;
      if (window.NHLive) NHLive.savedAlone(!!S.follow);
      S.title = t; S.body = S.base = b; S.checks = {}; S.folded = {}; S.type = typeNow;
      seen(res.version, t, b);
      if (JSON.stringify(ed.fields()) === JSON.stringify(typeNow)) S.typeDirty = false;
      if (currentBody() === b && currentTitle() === t && !S.typeDirty) clean();
      else { S.dirty = true; dirtySince = Date.now(); } // typed on meanwhile: that has its own timer
      S.meta.updated = Math.floor(Date.now() / 1000);
      setSave(NH.t(S.dirty ? 'save.unsaved' : 'save.saved'), S.dirty ? '' : 'ok');
      document.title = (t || NH.t('common.untitled')) + ' · NoteHop';
      if (A) NH.recent.update(token, { t: t });
      drawMeta();
      if (window.NHLive) mark(t, b, typeNow).then(function (m) { NHLive.saved({ v: res.version, m: m, f: typeNow }); });
    }).catch(function (x) {
      if (x.status !== 409) throw x;
      return api('POST', '/open', { poll: true }).then(function (d) {
        // Nobody saved, but somebody ticked something: take that in and save again.
        if (d.version === S.version) { S.dirty = true; S.pending = true; foldTicks(d.checks); return; }
        if (!(window.NHLive && NHLive.wanted())) return conflict();
        // Live, also while its connection is down: put the two together and save that. When the other text came from the
        // shared document this changes nothing but the version number.
        return decode(d).then(function (r) {
          S.dirty = true;
          if (NHLive.active() && !NHLive.leader() && S.askedFor !== d.version) {
            S.askedFor = d.version; // the tab that saves should do it; if it sleeps, this one does the next time
            NHLive.behind(d.version);
            clearTimeout(saveTimer);
            saveTimer = setTimeout(save, 4000);
            return;
          }
          if (d.version > S.version) takeIn(d.version, r.note);
          S.pending = true;
          foldTicks(d.checks);
        });
      });
    }).catch(function (x) {
      setSave(NH.t('err.save_failed'), 'err');
      if (!failures) NH.toast(x.message, 'err');
      // No connection, a busy server or too many saves: try again without waiting for the next key.
      if (!x.status || x.status === 429 || x.status >= 500) {
        clearTimeout(saveTimer);
        saveTimer = setTimeout(save, Math.max((x.retryAfter || 0) * 1000, Math.min(60000, 3000 * Math.pow(2, failures++))));
      }
    }).finally(function () {
      S.saving = false;
      if (S.pending) { S.pending = false; save(); }
    });
  }
  window.addEventListener('online', function () { if (S.dirty && ed) saveNow(); });

  function conflict() {
    setSave(NH.t('save.conflict'), 'err');
    var mine = h('button.btn.sm', { type: 'button' }, NH.t('save.keep_mine'));
    var theirs = h('button.btn.sm.primary', { type: 'button' }, NH.t('save.take_theirs'));
    banner('history', NH.t('save.conflict_text'), 'warn', h('span.btn-row', theirs, mine));
    $('#banner').classList.add('conflict');
    theirs.addEventListener('click', function () {
      NH.copy((currentTitle() ? '# ' + currentTitle() + '\n\n' : '') + ed.value, NH.t('save.mine_copied'));
      S.dirty = false;
      open(true).then(function () { drawBody(true); setSave(NH.t('save.latest_loaded'), 'ok'); $('#banner').className = 'banner hide'; });
    });
    mine.addEventListener('click', function () {
      api('POST', '/open', { poll: true }).then(function (d) {
        S.version = d.version;
        S.folded = d.checks || {};
        $('#banner').className = 'banner hide';
        save(true);
      });
    });
  }

  // Before the page goes because the account signed out: what is written is saved first, and stays here if it cannot be.
  NH.finishWork = function () {
    return new Promise(function (done, stay) {
      var until = Date.now() + 8000;
      (function check() {
        if (!S.dirty && !S.saving) return done();
        if (Date.now() > until) return stay();
        if (S.dirty && !S.saving && ed) saveNow();
        setTimeout(check, 200);
      })();
    });
  };

  function poll() {
    if (document.hidden || S.saving) return;
    open(true);
  }

  window.addEventListener('beforeunload', function (e) {
    if (S.dirty) { NH.leaving = true; saveNow(); e.preventDefault(); e.returnValue = ''; }
  });
  // A phone closes a page without asking: save as soon as it is out of sight.
  document.addEventListener('visibilitychange', function () { if (document.hidden && S.dirty && ed) saveNow(); });

  // ---------- appended entries ----------
  function canAppend() { return !S.meta.frozen && !!S.keys && (S.mode === 'edit' || S.mode === 'append'); }

  function drawEntries() {
    var sec = $('#entries'), list = $('#entry-list');
    sec.classList.toggle('hide', !S.entries.length && !canAppend());
    $('#entry-form').classList.toggle('hide', !canAppend());
    $('#entries-count').textContent = S.entries.length;
    list.replaceChildren.apply(list, S.entries.map(function (e) {
      var body = h('div.md.entry-body', { dir: 'auto' });
      if (e.broken) body.appendChild(h('p.faint', NH.t(e.inbox ? 'entry.broken_inbox' : 'entry.broken')));
      else NHMD.render(body, e.b, {});
      var head = h('div.entry-head', h('b', e.n || NH.t('entry.anon')), h('time.faint', { datetime: new Date(e.created * 1000).toISOString(), title: NH.date(e.created) }, NH.ago(e.created)));
      if (S.meta.admin && !S.meta.frozen) {
        var del = h('button.icon-btn.sm', { type: 'button', title: NH.t('entry.delete'), 'aria-label': NH.t('entry.delete') }, NH.icon('trash'));
        del.addEventListener('click', function () {
          NH.confirm(NH.t('entry.confirm_delete', { name: e.n || NH.t('entry.anon') }), { danger: true, anchor: del }).then(function (ok) {
            if (!ok) return;
            api('DELETE', '/entries/' + e.id).then(function () {
              S.entries = S.entries.filter(function (x) { return x.id !== e.id; });
              drawEntries();
            }, function (x) { NH.toast(x.message, 'err'); });
          });
        });
        head.appendChild(del);
      }
      return h('li.card.entry', head, body);
    }));
  }

  var nameInput = $('#entry-name'), entryText = $('#entry-text');
  nameInput.value = NH.store.get('nh_name', '');
  $('#entry-form').addEventListener('submit', function (e) {
    e.preventDefault();
    var b = entryText.value.trim(), n = nameInput.value.trim();
    if (!b) return;
    NH.store.set('nh_name', n);
    var btn = e.target.querySelector('button');
    btn.disabled = true;
    S.codec.encode({ n: n, b: b }).then(function (c) {
      return api('POST', '/entries', { content: c });
    }).then(function (res) {
      S.entries.push({ id: res.id, created: res.created, n: n, b: b });
      entryText.value = '';
      drawEntries();
      NH.toast(NH.t('entry.added'), 'ok');
    }, function (x) { NH.toast(x.message, 'err'); }).finally(function () { btn.disabled = false; });
  });
  entryText.addEventListener('keydown', function (e) {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); $('#entry-form').requestSubmit(); }
  });

  // ---------- admin: share, freeze, delete ----------
  function shareURL(t) { return NH.noteURL(t, { k: K }); }

  function linkRow(l, deletable) {
    var info = NH.modeInfo[l.mode];
    var url = shareURL(l.token);
    var copy = h('button.btn.sm', { type: 'button' }, NH.icon('copy'), NH.t('share.copy'));
    copy.addEventListener('click', function () { NH.copy(url, NH.t('share.link_copied', { mode: info.label })); });
    var qr = h('button.icon-btn.sm', { type: 'button', title: NH.t('share.qr'), 'aria-label': NH.t('share.qr') }, NH.icon('qr'));
    qr.addEventListener('click', function () { showQR(url, info.label); });
    var row = h('li.link-row', h('span.link-mode', NH.icon(info.icon), info.label),
      h('code.link-url', { title: url }, '/' + l.token), h('span.btn-row', copy, qr));
    // A basic note's link can be renamed; an encrypted note keeps its long link.
    if (!S.meta.encrypted) {
      var ren = h('button.icon-btn.sm', { type: 'button', title: NH.t('share.rename'), 'aria-label': NH.t('share.rename') }, NH.icon('edit'));
      ren.addEventListener('click', function () { renameRow(row, l); });
      row.lastChild.appendChild(ren);
    }
    if (deletable) {
      var del = h('button.icon-btn.sm', { type: 'button', title: NH.t('share.delete_link'), 'aria-label': NH.t('share.delete_link') }, NH.icon('trash'));
      del.addEventListener('click', function () {
        NH.confirm(NH.t('share.confirm_delete', { link: '/' + l.token }), { danger: true, ok: NH.t('share.delete_link'), anchor: del }).then(function (ok) {
          if (ok) api('DELETE', '/links/' + encodeURIComponent(l.token)).then(openShare, function (x) { NH.toast(x.message, 'err'); });
        });
      });
      row.lastChild.appendChild(del);
    }
    return row;
  }

  // The row turns into a small form: the name, Save and Cancel. "Add link" below only creates.
  function renameRow(row, l) {
    var input = h('input', { type: 'text', value: l.token, maxlength: 48, autocapitalize: 'off', spellcheck: 'false', 'aria-label': NH.t('share.rename'), pattern: '[a-z0-9][a-z0-9\\-]{2,47}' });
    input.addEventListener('input', function () { input.value = input.value.toLowerCase().replace(/[^a-z0-9-]/g, '-').replace(/^-+/, ''); });
    var save = h('button.btn.sm.primary', { type: 'submit' }, NH.t('share.rename_save'));
    var cancel = h('button.btn.sm.ghost', { type: 'button' }, NH.t('share.rename_cancel'));
    var form = h('form.link-rename', h('div.prefix', h('span', $('#add-link .prefix span').textContent), input), h('span.btn-row', save, cancel));
    cancel.addEventListener('click', openShare);
    form.addEventListener('submit', function (e) {
      e.preventDefault();
      var name = input.value.trim();
      if (!name || name === l.token) return openShare();
      save.disabled = true;
      api('PUT', '/links/' + encodeURIComponent(l.token), { slug: name }).then(function (r) {
        NH.toast(NH.t('share.renamed'), 'ok');
        // The page we are on has just moved: carry on at its new address, key and all. The list of notes on this device
        // moves along: under the old name it would look like a deleted note, and the owner link would be dropped.
        NH.recent.update(l.token, { token: r.token });
        if (l.token === token && S.password) try { sessionStorage.setItem('nh_pw_' + r.token, S.password); } catch (x) {}
        if (l.token === token) { location.replace(NH.noteURL(r.token, { k: K, a: A, edit: S.mode === 'edit' && A ? '1' : '' })); return; }
        openShare();
      }, function (x) { save.disabled = false; NH.toast(x.message, 'err'); input.focus(); });
    });
    row.replaceChildren(h('span.link-mode', NH.icon(NH.modeInfo[l.mode].icon), NH.modeInfo[l.mode].label), form);
    row.classList.add('renaming');
    input.focus();
    input.select();
  }

  // Basic <-> encrypted, owner only. The browser locks or unlocks the text; the server swaps it in.
  function drawKind() {
    var enc = !!S.meta.encrypted, sw = $('#kind-switch');
    $('#kind-title').textContent = NH.t(enc ? 'convert.now_enc' : 'convert.now_basic');
    $('#kind-text').textContent = NH.t(enc ? 'convert.text_enc' : 'convert.text_basic');
    // The key is in the link: only an encrypted note has the warning about where it gets pasted.
    $('#key-hint').classList.toggle('hide', !enc);
    sw.textContent = NH.t(enc ? 'convert.to_basic' : 'convert.to_enc');
    // A note with a password cannot change type: its proof is made differently in the two forms.
    sw.disabled = !!S.meta.frozen || !!S.meta.password;
    sw.title = S.meta.frozen ? NH.t('err.snapshot_read_only') : S.meta.password ? NH.t('convert.pw_blocked') : '';
  }
  function convertNote() {
    var toEnc = !S.meta.encrypted;
    if (!A || !K || !S.keys) return NH.toast(NH.t('convert.need_key'), 'err');
    NH.confirm(NH.t(toEnc ? 'convert.confirm_enc' : 'convert.confirm_basic'), { ok: NH.t(toEnc ? 'convert.to_enc' : 'convert.to_basic'), anchor: $('#kind-switch') })
      .then(function (ok) { if (ok) convertNow(toEnc); });
  }
  function convertNow(toEnc) {
    var sw = $('#kind-switch');
    sw.disabled = true;
    if (ed && S.dirty) saveNow();
    (function wait() {
      if (S.saving || S.dirty) return setTimeout(wait, 200);
      var codec = NHC.codec(toEnc, S.keys.aes), checks, again = false;
      // The text goes into the note again as a whole: with what others changed and ticked up to now.
      open(true).then(function () {
        if (S.saving || S.dirty) { again = true; return; } // a tick went into the text being written: save that first
        checks = S.checks;
        return codec.encode(Object.assign({ t: S.title, b: NHMD.applyChecks(S.body, checks) }, noteType()));
      }).then(function (content) {
        if (again) return wait();
        return api('POST', '/convert', { to: toEnc ? 'encrypted' : 'basic', content: content, version: S.version, checks: checks });
      }).then(function () {
        if (again) return;
        if (!toEnc && NH.recent) NH.recent.update(token, { p: false });
        NH.toast(NH.t(toEnc ? 'convert.done_enc' : 'convert.done_basic'), 'ok');
        setTimeout(function () { if (S.mode === 'edit') reloadToEdit(); else location.reload(); }, 600);
      }, function (x) { sw.disabled = false; NH.toast(x.message, 'err'); });
    })();
  }
  $('#kind-switch').addEventListener('click', convertNote);

  function openShare() {
    var dlg = $('#share-dlg');
    api('GET', '').then(function (m) {
      Object.assign(S.meta, { links: m.links, snapshots: m.snapshots });
      var links = m.links || [];
      var list = $('#link-list');
      list.replaceChildren.apply(list, links.map(function (l) {
        // The admin link uses one token; don't offer to delete the one we're on.
        return linkRow(l, links.length > 1 && l.token !== token);
      }));
      var snaps = m.snapshots || [];
      $('#snap-box').classList.toggle('hide', !snaps.length);
      var sl = $('#snap-list');
      sl.replaceChildren.apply(sl, snaps.map(function (s) {
        var url = shareURL(s.token);
        var copy = h('button.btn.sm', { type: 'button' }, NH.icon('copy'), NH.t('share.copy'));
        copy.addEventListener('click', function () { NH.copy(url, NH.t('share.snapshot_copied')); });
        // Made while the note was basic: its text is still readable without the key.
        var plain = m.encrypted && !s.encrypted;
        return h('li.link-row', h('span.link-mode', NH.icon('snow'), h('span.snap-when', h('span', NH.date(s.created)), plain ? h('span.pill.warn', NH.t('share.snapshot_basic')) : null)),
          h('a.link-url', { href: NH.noteURL(s.token, { k: K, a: A }) }, '/' + s.token), h('span.btn-row', copy));
      }));
      if (snaps.some(function (s) { return m.encrypted && !s.encrypted; })) sl.append(h('li.hint', NH.t('share.snapshot_basic_hint')));
      NH.$$('#new-mode option').forEach(function (o) { o.disabled = S.meta.frozen && o.value !== 'read'; });
      S.meta.encrypted = m.encrypted;
      drawKind();
      // An encrypted note's new links are random: only a basic note can have a name.
      $('#new-slug').closest('.prefix').classList.toggle('hide', !!S.meta.encrypted);
      if (window.NHAdv) NHAdv.draw(Object.assign({}, S.meta, m));
      // A burn-after-reading note can only get read links.
      if (S.meta.max_views > 0) NH.$$('#new-mode option').forEach(function (o) { if (o.value !== 'read') o.disabled = true; });
      if (!dlg.open) dlg.showModal();
    }, function (x) { NH.toast(x.message, 'err'); });
  }

  $('#add-link').addEventListener('submit', function (e) {
    e.preventDefault();
    var slugEl = $('#new-slug');
    api('POST', '/links', { mode: $('#new-mode').value, slug: slugEl.value.trim() }).then(function (l) {
      slugEl.value = '';
      NH.copy(shareURL(l.token), NH.t('share.new_copied'));
      openShare();
    }, function (x) { NH.toast(x.message, 'err'); });
  });
  $('#new-slug').addEventListener('input', function () {
    this.value = this.value.toLowerCase().replace(/[^a-z0-9-]/g, '-').replace(/^-+/, '');
  });
  $('#copy-admin').addEventListener('click', function () {
    NH.copy(NH.noteURL(token, { k: K, a: A }), NH.t('share.admin_copied'));
  });

  function showQR(url, label) {
    var qr = qrcode(0, 'M');
    qr.addData(url);
    qr.make();
    var src = qr.createDataURL(6, 2);
    var img = h('img', { src: src, alt: NH.t('qr.alt', { mode: label }), width: 240, height: 240 });
    var dl = h('a.btn.sm', { href: src, download: 'notehop-' + token + '.gif' }, NH.icon('qr'), NH.t('qr.download'));
    $('#qr-box').replaceChildren(img, dl);
    $('#qr-mode').textContent = NH.t('qr.note', { mode: label });
    $('#qr-dlg').showModal();
  }

  function freeze() {
    if (ed && S.dirty) saveNow();
    var go = function () {
      api('POST', '/freeze').then(function (l) {
        NH.copy(shareURL(l.token), NH.t('freeze.done'));
        openShare();
      }, function (x) { NH.toast(x.message, 'err'); });
    };
    NH.confirm(NH.t('freeze.confirm') + (S.meta.expires || S.meta.max_views || S.meta.open_at || S.meta.ip_limited ? ' ' + NH.t('freeze.limits') : ''), { ok: NH.t('note.freeze') }).then(function (ok) {
      // Wait for an in-flight save so the snapshot has the latest text.
      if (ok) (function wait() { if (S.saving || S.dirty) setTimeout(wait, 200); else go(); })();
    });
  }

  function removeNote() {
    NH.confirm(NH.t('note.confirm_delete'), { danger: true, subject: currentTitle() || '/' + token }).then(function (ok) {
      if (!ok) return;
      S.dirty = false;
      // Back to the list the note came from, with Undo there: My notes when signed in, else the
      // "On this device" list of the new-note page. app.js sends the DELETE once Undo is no longer offered.
      NH.deleteLater({ token: token, headers: headers(), title: currentTitle() }, document.body.dataset.user ? '/dashboard' : '/new');
    });
  }

  window.addEventListener('hashchange', function () { location.reload(); });

  // For extras.js (duplicate, export, present, …): read-only access to the
  // decrypted note and the link's keys.
  window.NHNote = {
    title: function () { return currentTitle(); },
    body: function () { return NHMD.applyChecks(currentBody(), S.mode === 'edit' ? {} : S.checks); },
    entries: function () { return S.entries.slice(); },
    meta: function () { return S.meta; },
    hasKey: function () { return !!S.keys; },
    encrypted: function () { return !!(S.meta && S.meta.encrypted); },
    type: function () { return noteType(); },
    view: function () { return $('#n-view'); },
    // for features.js
    token: token, key: function () { return K; }, admin: function () { return A; },
    password: function () { return S.password; },
    state: S, api: api, codec: function () { return S.codec; },
    editor: function () { return ed; },
    redraw: function () { drawBody(false); drawMeta(); },
    setText: function (title, body) { $('#n-title-input').value = title; ed.value = body; edited(); },
    // for live.js
    edited: edited, savedBy: savedBy, joined: joined, catchUp: function () { open('now'); }, mode: function () { return S.mode; }, keys: function () { return S.keys; },
    // The live sync on joining often brings the same text: don't redraw then.
    showBody: function (title, body) {
      if (title === S.title && body === S.body) return;
      S.title = title; S.body = body; drawBody(false);
    },
    // for blocks.js (forms): add an entry as this reader
    canAppend: function () { return canAppend(); },
    addEntry: function (n, b) {
      return S.codec.encode({ n: n, b: b }).then(function (c) { return api('POST', '/entries', { content: c }); }).then(function (res) {
        S.entries.push({ id: res.id, created: res.created, n: n, b: b });
        drawEntries();
      });
    },
    applyMeta: function (m) {
      ['lock_at', 'locked', 'open_at', 'sign_off', 'watermark', 'dms_days', 'reset', 'reset_at', 'ip_allow', 'ip_limited', 'decoy', 'suggestions',
        'watch', 'watch_key', 'inbox', 'inbox_key', 'inbox_old', 'profile']
        .forEach(function (f) { S.meta[f] = m[f]; });
      drawMeta();
    },
    onReady: function (fn) { readyFns.push(fn); if (S.ready) fn(); }
  };
  var readyFns = [];
  if (document.body.dataset.user) loadWiki();
  findDeviceKeys().then(start);
})();

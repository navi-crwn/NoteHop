// NoteHop shared helpers: theme, nav, toasts, the API client, and the
// "on this device" list. Loaded on every page before page scripts.
(function () {
  'use strict';
  var NH = window.NH = {};

  // Interface text: the catalog for the chosen language comes from
  // /i18n/<lang>.js (window.NH_I18N); English fills any gap server-side.
  // t('key', {name: value}) fills "{name}"; a value named "time" is unix
  // seconds and is shown as a local date.
  var CAT = window.NH_I18N || {};
  NH.lang = window.NH_LANG || 'en';
  NH.t = function (key, vars) {
    var s = Object.prototype.hasOwnProperty.call(CAT, key) ? CAT[key] : key;
    if (vars) Object.keys(vars).forEach(function (k) {
      var v = k === 'time' ? NH.date(vars[k]) : vars[k];
      s = pick(s, k, v).split('{' + k + '}').join(v);
    });
    return s;
  };
  // "{name|one|other}" is the word that goes with the number; Russian has three, "{name|one|few|many}". The same rule
  // as in internal/i18n/i18n.go (pluralForm); a number written for people ("1,234") counts by its digits.
  function pick(s, name, v) {
    var parts = s.split('{' + name + '|');
    return parts.length === 1 ? s : parts[0] + parts.slice(1).map(function (p) {
      var end = p.indexOf('}'), forms = p.slice(0, end).split('|');
      return forms[Math.min(pluralForm(v), forms.length - 1)] + p.slice(end + 1);
    }).join('');
  }
  function pluralForm(v) {
    var n = +String(v).replace(/\D/g, ''), d = n % 10, h = n % 100;
    if (NH.lang === 'ru') return d === 1 && h !== 11 ? 0 : d >= 2 && d <= 4 && (h < 12 || h > 14) ? 1 : 2;
    return n === 1 || (n === 0 && (NH.lang === 'fr' || NH.lang === 'pt-BR')) ? 0 : 1;
  }

  NH.$ = function (s, r) { return (r || document).querySelector(s); };
  NH.$$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };

  // h('a.btn.sm', {href: '/'}, 'text', child) builds elements without innerHTML.
  NH.h = function (spec, attrs) {
    var parts = spec.split('.');
    var el = document.createElement(parts[0] || 'div');
    if (parts.length > 1) el.className = parts.slice(1).join(' ');
    var kids = Array.prototype.slice.call(arguments, 2);
    if (attrs && (typeof attrs !== 'object' || attrs.nodeType || Array.isArray(attrs))) { kids.unshift(attrs); attrs = null; }
    kids = [].concat.apply([], kids); // children may be passed as an array
    if (attrs) Object.keys(attrs).forEach(function (k) {
      var v = attrs[k];
      if (v == null || v === false) return;
      if (k.slice(0, 2) === 'on') el.addEventListener(k.slice(2), v);
      else if (k === 'text') el.textContent = v;
      else el.setAttribute(k, v === true ? '' : v);
    });
    kids.forEach(function (c) { if (c != null && c !== false) el.append(c.nodeType ? c : String(c)); });
    return el;
  };

  // Tiny event bus between page scripts (e.g. slides → live presenter).
  var handlers = {};
  NH.on = function (name, fn) { (handlers[name] = handlers[name] || []).push(fn); };
  NH.emit = function (name, data) { (handlers[name] || []).forEach(function (fn) { fn(data); }); };

  // Keys of private notes (#k=…) or attachments (nh-file:…#…) pasted into a
  // public note become readable by anyone with its address.
  NH.leaksKeys = function (text) { return /[#&]k=[A-Za-z0-9_-]{20,}|nh-file:[A-Za-z0-9]{20}#/.test(text || ''); };

  NH.icon = function (name, cls) {
    var s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    if (cls) s.setAttribute('class', cls);
    var u = document.createElementNS('http://www.w3.org/2000/svg', 'use');
    u.setAttribute('href', '#i-' + name);
    s.appendChild(u);
    return s;
  };

  // Messages go above everything, also above a dialog that is open now: the last thing shown is on top.
  function raise(box) {
    if (!box.showPopover) return;
    if (box.matches(':popover-open')) box.hidePopover();
    box.showPopover();
  }
  NH.toast = function (msg, kind) {
    var box = document.getElementById('toasts');
    if (!box) return;
    var t = NH.h('div.toast' + (kind ? '.' + kind : ''), { role: 'status' }, msg);
    box.appendChild(t);
    raise(box);
    setTimeout(function () { t.classList.add('out'); }, 2600);
    setTimeout(function () { t.remove(); }, 3000);
  };

  NH.api = function (method, path, body, headers) {
    var init = { method: method, headers: Object.assign({}, headers || {}), credentials: 'same-origin' };
    // The vault generation this page was loaded with: the server refuses a write sealed with an older key (after a reset).
    if (document.body.dataset.epoch) init.headers['X-Vault-Epoch'] = document.body.dataset.epoch;
    if (body instanceof Uint8Array || body instanceof Blob) {
      init.headers['Content-Type'] = 'application/octet-stream';
      init.body = body;
    } else if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    // Sent while the page goes away: let the browser finish it (it allows 64 KB for that).
    if (typeof init.body === 'string' && init.body.length < 20000 && (NH.leaving || document.visibilityState === 'hidden')) init.keepalive = true;
    return fetch(path, init).then(function (r) {
      return r.text().then(function (txt) {
        var data = null;
        try { data = txt ? JSON.parse(txt) : {}; } catch (e) { data = { error: txt }; }
        if (!r.ok) {
          // The session went stale while this page was open: one reload lets the quiet re-check
          // run (never twice within 30 s, so a browser that drops cookies cannot loop).
          if (r.status === 401 && String(method).toUpperCase() === 'GET' && document.body.dataset.user && /^\/api\/(me|vault)/.test(path)) {
            var last = 0;
            try { last = +sessionStorage.getItem('nh_401') || 0; sessionStorage.setItem('nh_401', String(Date.now())); } catch (e) {}
            if (Date.now() - last > 30000) { location.reload(); return new Promise(function () {}); }
          }
          var msg = data && data.code && Object.prototype.hasOwnProperty.call(CAT, data.code) ? NH.t(data.code, data.vars) : (data && data.error);
          var err = new Error(msg || ('HTTP ' + r.status));
          err.code = data && data.code;
          err.status = r.status;
          err.retryAfter = +r.headers.get('Retry-After') || 0;
          throw err;
        }
        return data;
      });
    }, function () {
      var err = new Error(NH.t('err.network'));
      err.status = 0;
      throw err;
    });
  };

  // dir="auto": the browser works out the direction of the text again for every piece that is put in, so a long note
  // took ten seconds. This takes the attribute off while f fills el, and puts it back once.
  NH.fill = function (el, f) {
    var dir = el.getAttribute('dir');
    if (dir !== 'auto') return f();
    el.removeAttribute('dir');
    try { return f(); } finally { el.setAttribute('dir', dir); }
  };
  NH.setText = function (field, text) { NH.fill(field, function () { field.value = text; }); };
  // The same for a long text that somebody pastes: the browser puts it in itself, right after this event.
  document.addEventListener('paste', function (e) {
    var t = e.target, text = e.clipboardData && e.clipboardData.getData('text/plain');
    if (!text || text.length < 20000 || !t.matches || !t.matches('textarea[dir=auto]')) return;
    t.removeAttribute('dir');
    setTimeout(function () { t.setAttribute('dir', 'auto'); }, 0);
  }, true);

  // "Open it if I'm away" on a note that ends first: it would be deleted without ever opening. What to tell its owner.
  NH.awayTooLate = function (m) {
    return m.dms_days > 0 && m.expires > 0 && m.open_at >= m.expires ? NH.t('dms.late', { expires: NH.date(m.expires), time: m.open_at }) : '';
  };

  // Replies as text below a note, for a file or a copy.
  NH.repliesText = function (list) {
    return !list.length ? '' : '\n\n---\n\n' + list.map(function (e) {
      return '**' + (e.n || NH.t('entry.anon')) + '** · ' + new Date(e.created * 1000).toISOString().slice(0, 16).replace('T', ' ') + '\n\n' + e.b;
    }).join('\n\n');
  };

  // Every note of the account; the server sends them 500 at a time.
  NH.myNotes = function () {
    var all = [];
    return (function page(before) {
      return NH.apiWait('GET', '/api/me/notes' + (before ? '?before=' + before : '')).then(function (r) {
        all = all.concat(r.notes);
        return r.next ? page(r.next) : all;
      });
    })('');
  };
  // One request about many notes, in parts the server takes (500 each).
  NH.bulkParts = function (tokens) {
    var parts = [];
    for (var i = 0; i < tokens.length; i += 500) parts.push(tokens.slice(i, i + 500));
    return parts;
  };

  // For work on many notes one after another (import, export): past the server's limit per minute it waits as long as
  // the server says and asks again, so no note is left out for being too fast. A longer wait is an answer, not a pause.
  NH.apiWait = function (method, path, body, headers) {
    var tries = 0;
    return (function go() {
      return NH.api(method, path, body, headers).catch(function (x) {
        if (x.status !== 429 || !x.retryAfter || x.retryAfter > 60 || ++tries > 5) throw x;
        return new Promise(function (done) { setTimeout(done, x.retryAfter * 1000); }).then(go);
      });
    })();
  };

  // ---------- delete with Undo ----------
  // A deleted note is gone for good on the server, so the DELETE waits: the page that asked hands the note over
  // here and moves on (the note page goes back to My notes), a toast offers Undo for UNDO_MS, and only then the
  // request is sent. Leaving the page sends it at once (keepalive), so a closed tab never keeps a note alive.
  var PENDING = 'nh_pending_delete', UNDO_MS = 8000, pendingTimer = null, handingOff = false;
  function readPending() { try { return JSON.parse(sessionStorage.getItem(PENDING) || 'null'); } catch (e) { return null; } }
  function writePending(p) { try { if (p) sessionStorage.setItem(PENDING, JSON.stringify(p)); else sessionStorage.removeItem(PENDING); } catch (e) {} }
  function sendDelete(p, keepalive) {
    writePending(null);
    clearTimeout(pendingTimer);
    var hd = Object.assign({}, p.h || {});
    if (document.body.dataset.epoch) hd['X-Vault-Epoch'] = document.body.dataset.epoch;
    var toks = p.tokens || [p.token];
    var done = function () { toks.forEach(function (t) { NH.recent.remove(t); if (NH.emit) NH.emit('note-deleted', t); }); };
    // Several notes from My notes go in one request (500 at a time), which deletes only the signed-in account's own notes.
    if (p.tokens && p.tokens.length > 500) return NH.bulkParts(p.tokens).forEach(function (part) { sendDelete({ tokens: part }, keepalive); });
    var path = p.tokens ? '/api/me/notes/bulk' : '/api/n/' + encodeURIComponent(p.token);
    var method = p.tokens ? 'POST' : 'DELETE', body = p.tokens ? { action: 'delete', tokens: p.tokens } : undefined;
    if (keepalive) {
      if (body) hd['Content-Type'] = 'application/json';
      try { fetch(path, { method: method, headers: hd, body: body ? JSON.stringify(body) : undefined, credentials: 'same-origin', keepalive: true }); } catch (e) {}
      return done();
    }
    NH.api(method, path, body, p.h || {}).then(done, function (x) {
      if (x.status === 404) return done(); // already gone
      NH.toast(x.message, 'err');
      if (NH.emit) toks.forEach(function (t) { NH.emit('note-delete-failed', t); });
    });
  }
  // item: {token, headers, title}; then: a page to go to, which shows the Undo toast instead of this one.
  // item.tokens instead of item.token: several notes of the signed-in account, deleted together (My notes).
  NH.deleteLater = function (item, then) {
    // A second delete while one waits: the first one goes out now.
    var prev = readPending();
    if (prev && (item.tokens || prev.token !== item.token)) sendDelete(prev);
    writePending(item.tokens ? { tokens: item.tokens, h: {}, t: '', at: Date.now() + UNDO_MS }
      : { token: item.token, h: item.headers || {}, t: item.title || '', at: Date.now() + UNDO_MS });
    if (then) { handingOff = true; location.href = then; return; }
    showPending();
  };
  NH.pendingDelete = function () { var p = readPending(); return p ? p.token || '' : ''; };
  // Every note waiting for its Undo time, one or many.
  NH.pendingDeletes = function () { var p = readPending(); return p ? p.tokens || [p.token] : []; };
  function showPending() {
    var p = readPending(), box = document.getElementById('toasts');
    if (!p) return;
    var left = p.at - Date.now();
    if (left <= 0 || !box) return sendDelete(p);
    var undo = NH.h('button.btn.sm', { type: 'button' }, NH.t('undo.btn'));
    var t = NH.h('div.toast.undo', { role: 'status' }, NH.h('span', p.tokens ? NH.t('undo.deleted_many', { n: p.tokens.length }) : p.t ? NH.t('undo.deleted_named', { title: p.t }) : NH.t('undo.deleted')), undo);
    box.appendChild(t);
    raise(box);
    function close() { t.classList.add('out'); setTimeout(function () { t.remove(); }, 400); }
    undo.addEventListener('click', function () {
      clearTimeout(pendingTimer);
      writePending(null);
      close();
      NH.toast(NH.t('undo.kept'), 'ok');
      if (NH.emit) (p.tokens || [p.token]).forEach(function (t) { NH.emit('note-restored', t); });
    });
    clearTimeout(pendingTimer);
    pendingTimer = setTimeout(function () { close(); var q = readPending(); if (q && q.at === p.at) sendDelete(q); }, left);
  }
  window.addEventListener('pagehide', function () { var p = readPending(); if (p && !handingOff) sendDelete(p, true); });
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', showPending); else setTimeout(showPending, 0);

  NH.copy = function (text, msg) {
    var done = function () { NH.toast(msg || NH.t('js.copied'), 'ok'); };
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).then(done, function () { fallback(); });
    }
    fallback();
    function fallback() {
      var ta = NH.h('textarea.sr', { readonly: true });
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      try { document.execCommand('copy'); done(); } catch (e) { NH.toast(NH.t('js.copy_failed'), 'err'); }
      ta.remove();
    }
    return Promise.resolve();
  };

  // Questions and name prompts use the HOP family's shared dialogs (hop-ui.js from hel.ink, see
  // base.html) and fall back to the browser's own when that script is not there: offline,
  // blocked, or not deployed yet. Both answer with a Promise.
  //   NH.confirm(text | {title, message}, {danger, subject, ok, anchor}) → true / false
  //   NH.prompt({title, label, value, maxlength})                        → the text, or null
  // A plain text is split after its first sentence: the question is the title, the rest the message.
  function parts(text) {
    var m = /^(.*?(?:[?？。!！]|\.(?=\s)))\s*([\s\S]*)$/.exec(String(text));
    return m && m[2] ? { title: m[1], message: m[2] } : { title: String(text) };
  }
  NH.confirm = function (text, opts) {
    var o = Object.assign(typeof text === 'string' ? parts(text) : text, opts || {});
    if (window.HopUI && HopUI.confirm) return HopUI.confirm(o);
    return Promise.resolve(window.confirm([o.title, o.message].filter(Boolean).join('\n\n')));
  };
  // Full screen for an editor: it covers the whole window, the dashboard's sidebar, top bar and footer are put out of
  // reach (inert, so neither the keyboard nor a screen reader walks into them), Escape or the button leaves it, and
  // the focus goes back to the button. Nothing is remembered: the next page starts normal.
  NH.fullscreen = function (root, btn) {
    var hidden = '#shell-side, .shell-top, .shell-foot, .skip', on = false;
    function set(v) {
      on = v;
      root.classList.toggle('wr-full', on);
      document.body.classList.toggle('wr-full-on', on);
      NH.$$(hidden).forEach(function (e) { if (on) e.setAttribute('inert', ''); else e.removeAttribute('inert'); });
      NH.$$('[data-full-toggle]', root).forEach(function (b) {
        b.setAttribute('aria-pressed', String(on));
        var s = b.querySelector('span'), t = NH.t(on ? 'web.exit_full' : 'web.full');
        if (s) s.textContent = t; else { b.setAttribute('aria-label', t); b.title = t; }
      });
      if (!on && btn) btn.focus();
    }
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape' && on && !document.querySelector('dialog[open]')) { e.preventDefault(); set(false); } });
    return { toggle: function () { set(!on); }, set: set };
  };
  NH.prompt = function (opts) {
    if (window.HopUI && HopUI.prompt) return HopUI.prompt(opts);
    return Promise.resolve(window.prompt(opts.title || opts.label || '', opts.value || ''));
  };

  NH.store = {
    get: function (k, def) { try { var v = localStorage.getItem(k); return v == null ? def : JSON.parse(v); } catch (e) { return def; } },
    set: function (k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (e) {} },
    del: function (k) { try { localStorage.removeItem(k); } catch (e) {} }
  };

  // Owner links this browser remembers, with the key: notes made without an account, and notes of an account whose key
  // could not go into the vault (it was closed). A note whose key is in the account is not listed: whoever uses the
  // browser after "Lock" or "Sign out" could open it.
  NH.recent = {
    all: function () { return NH.store.get('nh_recent', []); },
    add: function (item) {
      var list = NH.recent.all().filter(function (x) { return x.token !== item.token; });
      list.unshift(item);
      NH.store.set('nh_recent', list.slice(0, 50));
    },
    update: function (token, patch) {
      NH.store.set('nh_recent', NH.recent.all().map(function (x) { return x.token === token ? Object.assign(x, patch) : x; }));
    },
    remove: function (token) { NH.store.set('nh_recent', NH.recent.all().filter(function (x) { return x.token !== token; })); },
    clear: function () { NH.store.del('nh_recent'); },
    // Takes the account's notes off this browser's list, before the vault is locked or the account signed out. With the
    // vault open a key that is only here goes into the account first. Resolves with the entries that had to stay, because
    // nothing shows that the account has their key: throwing that away would close the note for good.
    settle: function (notes) {
      var list = NH.recent.all();
      if (!list.length) return Promise.resolve([]);
      return Promise.all([notes || NH.myNotes(), needCrypto()]).then(function (r) {
        var mine = {}, vault = NHC.vault();
        r[0].forEach(function (n) { mine[n.token] = n; });
        return Promise.all(list.map(function (x) {
          var n = mine[x.token];
          if (!n) return null; // a guest's note
          // The account can always give a basic note new keys (takeover.go).
          var safe = !n.encrypted && n.blob ? Promise.resolve(true)
            : !vault ? Promise.resolve(false)
            : n.blob ? vault.open(n.blob).then(function (v) { return v.k === x.k; }, function () { return false; })
            : NH.recent.claim(x, vault).then(function () { return true; }, function (e) { return e.status === 404; });
          return safe.then(function (ok) { if (ok) { NH.recent.remove(x.token); return null; } return x; });
        }));
      }).then(function (left) { return left.filter(Boolean); });
    },
    // Puts the key of a note into the account's vault, with the owner link this browser has.
    claim: function (x, vault) {
      return vault.seal({ t: x.t || '', k: x.k, a: x.a, p: '' }).then(function (blob) {
        return NH.api('POST', '/api/n/' + encodeURIComponent(x.token) + '/claim', { owner_blob: blob }, { 'X-Admin': x.a });
      });
    }
  };
  // Pages without notes of their own (help, status) do not load crypto.js; it comes from where this file came from.
  var ownSrc = document.currentScript && document.currentScript.src;
  function needCrypto() {
    if (window.NHC) return Promise.resolve();
    return new Promise(function (done, fail) {
      var s = document.createElement('script');
      s.src = ownSrc.replace('/app.js', '/crypto.js');
      s.onload = done; s.onerror = fail;
      document.head.appendChild(s);
    });
  }
  // Not longer than ten seconds: a slow server must not keep anybody from signing out.
  function settled() {
    return Promise.race([NH.recent.settle(), new Promise(function (done, fail) { setTimeout(fail, 10000); })])
      .catch(function () { return NH.recent.all(); });
  }
  NH.lockVault = function () {
    return settled().then(function () { NH.store.del('nh_vault'); });
  };

  // Notes live at /TOKEN. Owner links stay on the main site; links for
  // readers use the short domain when one is configured (it redirects to
  // the main site, and the browser keeps the #fragment).
  NH.noteURL = function (token, frag) {
    var q = new URLSearchParams();
    Object.keys(frag || {}).forEach(function (k) { if (frag[k]) q.set(k, frag[k]); });
    var s = q.toString(), d = document.body.dataset;
    var base = (frag && frag.a) || !d.share ? (d.main || location.origin) : d.share;
    return base + '/' + encodeURIComponent(token) + (s ? '#' + s : '');
  };

  var rtf = window.Intl && Intl.RelativeTimeFormat ? new Intl.RelativeTimeFormat(NH.lang, { numeric: 'auto' }) : null;
  // Offline support (sw.js). Only on secure origins, where browsers allow it.
  if ('serviceWorker' in navigator && window.isSecureContext) {
    window.addEventListener('load', function () { navigator.serviceWorker.register('/sw.js').catch(function () {}); });
  }

  // Server-rendered times: <time data-unix="…"> gets the reader's locale and zone.
  document.addEventListener('DOMContentLoaded', function () {
    NH.$$('time[data-unix]').forEach(function (t) {
      var u = +t.dataset.unix;
      if (!u) return;
      t.textContent = NH.date(u);
      t.dateTime = new Date(u * 1000).toISOString();
    });
  });

  NH.ago = function (unix) {
    var diff = unix - Date.now() / 1000, a = Math.abs(diff);
    var units = [[60, 'second', 1], [3600, 'minute', 60], [86400, 'hour', 3600], [604800, 'day', 86400], [2629800, 'week', 604800], [31557600, 'month', 2629800], [Infinity, 'year', 31557600]];
    for (var i = 0; i < units.length; i++) {
      if (a < units[i][0]) {
        var n = Math.round(diff / units[i][2]);
        return rtf ? rtf.format(n, units[i][1]) : new Date(unix * 1000).toLocaleString(NH.lang);
      }
    }
  };
  NH.date = function (unix) {
    return new Date(unix * 1000).toLocaleString(NH.lang, { dateStyle: 'medium', timeStyle: 'short' });
  };

  NH.modeInfo = {
    edit: { label: NH.t('mode.edit'), icon: 'edit' },
    read: { label: NH.t('mode.read'), icon: 'eye' },
    append: { label: NH.t('mode.append'), icon: 'append' },
    check: { label: NH.t('mode.check'), icon: 'check' },
    suggest: { label: NH.t('mode.suggest'), icon: 'suggest' }
  };

  // ---------- chrome ----------
  var themeBtn = document.getElementById('theme');
  if (themeBtn) themeBtn.addEventListener('click', function () {
    var root = document.documentElement;
    var dark = root.dataset.theme ? root.dataset.theme === 'dark' : !matchMedia('(prefers-color-scheme: light)').matches;
    root.dataset.theme = dark ? 'light' : 'dark';
    window.hopPref('hop_theme', root.dataset.theme);
    try { localStorage.setItem('theme', root.dataset.theme); } catch (e) {}
  });
  var burger = document.getElementById('burger'), nav = document.getElementById('nav');
  function setNav(open) { nav.classList.toggle('open', open); burger.setAttribute('aria-expanded', String(open)); }
  if (burger && nav) {
    burger.setAttribute('aria-expanded', 'false');
    burger.addEventListener('click', function (e) { e.stopPropagation(); setNav(!nav.classList.contains('open')); });
    document.addEventListener('click', function (e) { if (nav.classList.contains('open') && !e.target.closest('.nav-links')) setNav(false); });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && nav.classList.contains('open')) { setNav(false); burger.focus(); }
    });
  }
  // Dropdown menus (language, account, "More" on a note): the button says whether its menu is open,
  // Escape closes it and gives the focus back, and a menu that would run off the screen opens
  // from the other edge of its button instead.
  function closeMenus(except) {
    NH.$$('.menu.open').forEach(function (m) { if (m !== except) { m.classList.remove('open'); m.firstElementChild.setAttribute('aria-expanded', 'false'); } });
  }
  NH.$$('.menu').forEach(function (menu) {
    var btn = menu.firstElementChild;
    btn.setAttribute('aria-expanded', 'false');
    btn.addEventListener('click', function (e) {
      e.stopPropagation();
      closeMenus(menu);
      var open = menu.classList.toggle('open');
      btn.setAttribute('aria-expanded', String(open));
      menu.classList.remove('flip');
      var list = menu.querySelector('.menu-list');
      if (open && list) { var r = list.getBoundingClientRect(); if (r.left < 8 || r.right > innerWidth - 8) menu.classList.add('flip'); }
    });
    // A choice closes the menu. The focus goes to the button that opened it first: a dialog gives the focus back to
    // where it was, and the menu item is hidden by then.
    menu.addEventListener('click', function (e) {
      if (!e.target.closest('.menu-list button, .menu-list a')) return;
      [btn].concat(NH.$$('[data-for="' + menu.id + '"]')).some(function (b) { return b.offsetWidth && (b.focus(), true); });
    }, true);
  });
  // Colour palette: one choice for the whole family, kept in the hop_palette cookie (theme.js reads it before paint).
  (function () {
    var root = document.documentElement, cur = root.dataset.palette || '';
    NH.$$('button[data-palette]').forEach(function (b) {
      b.setAttribute('aria-pressed', String(b.dataset.palette === cur));
      b.addEventListener('click', function () {
        var v = b.dataset.palette;
        if (v) root.dataset.palette = v; else root.removeAttribute('data-palette');
        window.hopPref('hop_palette', v || 'classic'); // the family cookie, written like hop_theme; classic = no attribute
        NH.$$('button[data-palette]').forEach(function (x) { x.setAttribute('aria-pressed', String(x.dataset.palette === v)); });
      });
    });
  })();
  document.addEventListener('click', function () { closeMenus(); });
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') return;
    var open = document.querySelector('.menu.open');
    if (!open) return;
    closeMenus();
    open.firstElementChild.focus();
  });
  // Language: remember it in a cookie and reload in place, keeping the #key
  // part of note links (a plain ?lang= link would drop it).
  NH.$$('[data-lang]').forEach(function (a) {
    a.addEventListener('click', function (e) {
      e.preventDefault();
      window.hopPref('hop_lang', a.dataset.lang);
      location.reload();
    });
  });
  // A HOP ID session the account server has not vouched for lately (the page says so with
  // data-stale): one quiet trip through it, on page load only. Same account: the page comes
  // back as it was; another account or none: the session here is replaced or ended.
  // Never from a page where text may be typed and not yet saved, never twice (the way back
  // carries _rc=1), and never from a note link: its #key is not something to send round.
  (function recheck() {
    var u = new URL(location.href);
    if (u.searchParams.has('_rc')) {
      u.searchParams.delete('_rc');
      history.replaceState(null, '', u.pathname + u.search + u.hash);
      return;
    }
    var b = document.body;
    if (b.dataset.stale !== '1') return;
    if (/^(note|new|login|register|recover|vault|error|offline)$/.test(b.dataset.page || '')) return;
    if (location.hash.length > 1) return;
    var typed = NH.$$('textarea, [contenteditable="true"]').some(function (f) {
      return (f.value !== undefined ? f.value : f.textContent).trim() !== '';
    });
    if (typed) return;
    location.replace('/auth/sso?prompt=none&next=' + encodeURIComponent(location.pathname + location.search));
  })();

  // ---------- signed out: here, in another tab, or at the hub ----------
  // nh_out is the time this browser last signed out. The hub signs people out of all its apps without opening a page
  // of this one; the server leaves a cookie then (sso.go), and the next page does the rest.
  var account = document.body.dataset.vid || document.body.dataset.user || '';
  function forgetAccount() {
    NH.store.del('nh_vault');
    // Passwords on their way from one page to the next.
    try { Object.keys(sessionStorage).forEach(function (k) { if (k.indexOf('nh_pw_') === 0) sessionStorage.removeItem(k); }); } catch (e) {}
    NH.store.set('nh_out', Date.now());
    // The offline worker's copies: pages with this account's name on them, and the account's notes.
    if (!window.caches) return Promise.resolve();
    return caches.keys().then(function (names) {
      return Promise.all(names.map(function (name) {
        return caches.open(name).then(function (c) {
          return c.keys().then(function (reqs) {
            return Promise.all(reqs.map(function (r) {
              if (/\/(static|i18n)\//.test(r.url)) return null;
              return c.match(r, { ignoreVary: true }).then(function (res) { return res ? res.text() : ''; }).then(function (t) {
                if (/<body[^>]* data-user="/.test(t) || /"owned":true/.test(t) && /\/__(open|meta)\//.test(r.url)) return c.delete(r, { ignoreVary: true });
              });
            }));
          });
        });
      }));
    }).catch(function () {});
  }
  // The page goes from the screen at once: without a connection, or with one that says nothing, loading takes its time.
  function reloadHidden() { document.documentElement.style.visibility = 'hidden'; location.reload(); }
  if (/(^|; )nh_out=1/.test(document.cookie)) {
    document.cookie = 'nh_out=; Path=/; Max-Age=0';
    var forgot = forgetAccount();
    if (account) { document.documentElement.style.visibility = 'hidden'; forgot.then(reloadHidden); } // a stored page of the account that was just signed out
  }
  var opened = Date.now();
  // A page of the account must not stay on the screen: Back may bring it from memory, another tab may still show it.
  // Text nobody has saved stays where it is.
  function leaveIfOut() {
    if (/(^|; )nh_out=1/.test(document.cookie)) { document.cookie = 'nh_out=; Path=/; Max-Age=0'; forgetAccount(); }
    if (!account || !(NH.store.get('nh_out', 0) > opened)) return;
    if (document.body.dataset.page === 'new' && NH.$$('#title, textarea').some(function (f) { return f.value.trim(); })) return;
    (NH.finishWork ? NH.finishWork() : Promise.resolve()).then(reloadHidden, function () {});
  }
  window.addEventListener('pageshow', function (e) { if (e.persisted) leaveIfOut(); });
  document.addEventListener('visibilitychange', function () { if (!document.hidden) leaveIfOut(); });
  window.addEventListener('storage', function (e) {
    if (e.key === 'nh_out') leaveIfOut();
    else if (e.key === 'nh_vault' && !e.newValue && document.body.dataset.page === 'dashboard') location.reload(); // locked in another tab
  });
  // A note of the account whose key the vault has: its full address is in this tab's history, and Back would open it for
  // whoever comes next. The page marks that entry with the account, and does not open it once that account signed out here.
  NH.markOwn = function () { if (account && window.NHC && NHC.vault()) history.replaceState(Object.assign({}, history.state, { own: account }), ''); };
  NH.closedToYou = function () { var own = (history.state || {}).own; return !!own && own !== account && !!NH.store.get('nh_out', 0); };

  var logout = document.getElementById('logout');
  if (logout) logout.addEventListener('click', function () {
    logout.disabled = true;
    settled().then(function (left) {
      return !left.length || NH.confirm({ title: NH.t('out.title'), message: NH.t('out.left', { n: left.length }), ok: NH.t('out.anyway'), danger: true });
    }).then(function (go) {
      if (!go) { logout.disabled = false; return; }
      return NH.api('POST', '/api/logout', {}).then(function (d) {
        account = ''; // this page is on its way out already
        return forgetAccount().then(function () { location.href = (d && d.next) || '/'; });
      });
    }).catch(function (x) { logout.disabled = false; NH.toast(x.message, 'err'); }); // still signed in: say so
  });
  // The vault in the account menu: the key and the account's notes stay in this browser until Sign out
  // or "Lock"; "Unlock" asks for it again (the vault page for a HOP ID account,
  // the sign-in page for a local one) and comes back here.
  var mv = document.getElementById('menu-vault');
  if (mv && document.body.dataset.user) {
    var vaultOpen = !!NH.store.get('nh_vault', null);
    mv.querySelector('span').textContent = NH.t(vaultOpen ? 'nav.vault_lock' : 'nav.vault_unlock');
    mv.querySelector('use').setAttribute('href', vaultOpen ? '#i-lock' : '#i-unlock');
    mv.classList.remove('hide');
    mv.addEventListener('click', function () {
      if (vaultOpen) { mv.disabled = true; NH.lockVault().then(function () { location.reload(); }); return; }
      location.href = '/vault?next=' + encodeURIComponent(location.pathname);
    });
  }
  document.addEventListener('click', function (e) {
    var c = e.target.closest('[data-close]');
    if (c) { var d = c.closest('dialog'); if (d) d.close(); }
  });
  // Click on the backdrop closes a dialog.
  document.addEventListener('mousedown', function (e) {
    if (e.target.tagName === 'DIALOG') {
      var r = e.target.getBoundingClientRect();
      if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) e.target.close();
    }
  });
})();

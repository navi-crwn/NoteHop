// "My notes": the server returns opaque blobs; this browser's vault key opens them.
// Every row is in one of four states, and the page says which one:
//   open      the vault opened the blob: title, key and owner link are known;
//   closed    the vault is not open in this browser (the blob is there);
//   mismatch  the vault is open but doesn't open the blob (another key);
//   nokey     the blob is empty: the note was made while the vault was closed.
// A basic note is named and linked from the server in every state, because the
// server can read it anyway. An encrypted note has no title without the key.
(function () {
  'use strict';
  // The site's notice: shown unless this person closed this very notice in the last 7 days.
  (function () {
    var card = document.getElementById('announce');
    if (!card) return;
    var key = 'nh_announce_' + card.dataset.id, week = 7 * 86400000, at = 0;
    try { at = +localStorage.getItem(key) || 0; } catch (e) {}
    if (!at || Date.now() - at > week) card.hidden = false;
    document.getElementById('announce-close').addEventListener('click', function () {
      card.hidden = true;
      try { localStorage.setItem(key, String(Date.now())); } catch (e) {}
    });
  })();
  var $ = NH.$, h = NH.h;
  var ul = $('#mine'), filter = $('#filter'), rows = [], allRows = [], encCount = 0;
  var vault = NHC.vault();
  // Two views of the same account: My notes (every note, basic and encrypted, in one list) and the Vault
  // (only the encrypted notes, with the vault's own tools).
  var dashEl = $('#dash'), basicView = !dashEl || dashEl.dataset.view !== 'vault';
  var unlockHref = '/vault?next=/dashboard'; // the vault page asks a password account for its password
  function now() { return Date.now() / 1000; }
  function reload() { setTimeout(function () { location.reload(); }, 800); }
  function lockAgain() { NH.lockVault().then(function () { location.reload(); }); }
  function enterAgain() { NH.store.del('nh_vault'); location.href = unlockHref; }

  // ---------- what the page says about the vault ----------
  // In the Vault view always; in My notes once the account has encrypted notes (after the list has loaded), so a
  // locked vault reads "6 private notes are locked" instead of an empty list.
  if (!basicView) $('#dash-lead').textContent = NH.t(vault ? 'dash.lead' : 'dash.lead_locked');
  function vaultState() {
    var box = $('#vault-state');
    if (!box || (basicView && !encCount)) return;
    box.hidden = false;
    if (vault) {
      var lock = h('button.btn.sm.ghost', { type: 'button' }, NH.icon('lock'), NH.t('dash.vault_lock'));
      lock.addEventListener('click', lockAgain);
      box.replaceChildren(NH.icon('unlock'), h('span', NH.t('dash.vault_open')), lock);
    } else {
      box.replaceChildren(NH.icon('lock'), h('span', basicView ? NH.t('dash.locked_count', { n: encCount }) : NH.t('dash.vault_closed')),
        h('a.btn.sm.primary', { href: unlockHref }, NH.icon('key'), NH.t('dash.vault_unlock')));
      $('#vault-locked').classList.remove('hide');
    }
  }
  if (!basicView) vaultState();

  // ---------- sort (kept in this browser) ----------
  var sortSel = $('#sort'), sortBy = NH.store.get('nh_dash_sort', 'changed');
  if (sortSel) {
    if (!sortSel.querySelector('option[value="' + sortBy + '"]')) sortBy = 'changed';
    sortSel.value = sortBy;
    sortSel.addEventListener('change', function () { sortBy = sortSel.value; NH.store.set('nh_dash_sort', sortBy); draw(); });
  }
  function sorted(list) {
    var by = {
      changed: function (a, b) { return b.n.updated - a.n.updated; },
      created: function (a, b) { return b.n.created - a.n.created; },
      opened: function (a, b) { return (b.n.last_open || 0) - (a.n.last_open || 0) || b.n.updated - a.n.updated; },
      // Locked titles sort after named ones: there is nothing to sort them by.
      title: function (a, b) { return (name(a) ? 0 : 1) - (name(b) ? 0 : 1) || shownName(a).localeCompare(shownName(b), document.documentElement.lang || undefined, { sensitivity: 'base' }); }
    }[sortBy] || function () { return 0; };
    return list.slice().sort(by);
  }

  // The name a row is shown and searched by: from the vault, else from the
  // server (basic notes), else nothing.
  function name(r) { return r.title || r.n.title || ''; }
  function shownName(r) {
    if (name(r)) return name(r);
    if (!r.n.encrypted) return '/' + r.n.token;
    return r.locked ? NH.t('dash.title_' + r.why) : NH.t('common.untitled');
  }
  function lockedTitles() { return rows.filter(function (r) { return r.locked && r.n.encrypted; }).length; }

  // ---------- smart groups ----------
  // Groups that need the note text (to-dos, links, code) decrypt each note in
  // this browser with its admin link, which doesn't use up burn views.
  var group = 'all';
  // Notes untouched for 90 days are archived: out of "All", in "Archived".
  function archived(r) { return Math.max(r.n.updated, r.n.last_open || 0) < now() - 90 * 86400; }
  var GROUPS = {
    all: function (r) { return !archived(r); },
    archived: archived,
    todo: function (r) { return r.text != null && /^\s*(?:[-*+]|\d+[.)])\s+\[ \]/m.test(r.text); },
    links: function (r) { return r.text != null && /https?:\/\//.test(r.text); },
    code: function (r) { return r.text != null && /^\s*(```|~~~)/m.test(r.text); },
    timed: function (r) { return !!(r.n.expires || r.n.max_views); },
    snapshots: function (r) { return !!r.n.frozen; },
    basic: function (r) { return !r.n.encrypted && !archived(r); },
    encrypted: function (r) { return !!r.n.encrypted && !archived(r); }
  };
  var needsText = { todo: 1, links: 1, code: 1 };
  // A note's text: with its key as the owner (no view spent); a basic note
  // without the key as a plain visitor would read it, but as a refresh (poll)
  // so it costs no view either. A burn-after-reading note refuses that and
  // stays unread here. An encrypted note without its key can't be read at all.
  function readable(r) { return !!r.k || !r.n.encrypted; }
  function noteText(r) {
    if (r.text !== undefined) return Promise.resolve(r.text);
    if (!readable(r)) { r.text = null; return Promise.resolve(null); }
    var path = '/api/n/' + encodeURIComponent(r.n.token), hdr = r.a ? { 'X-Admin': r.a } : {};
    return NH.apiWait('GET', path, undefined, hdr).then(function (meta) {
      if (!r.k) return NH.apiWait('POST', path + '/open', { poll: true }).then(function (d) { return whole(NHC.codec(false), d); });
      return NHC.noteKeys(r.k, r.p || '', meta.salt).then(function (keys) {
        hdr['X-Write'] = keys.write;
        return NH.apiWait('POST', path + '/open', { poll: !!(meta.max_views && !meta.admin) }, hdr).then(function (d) {
          return whole(NHC.codec(meta.encrypted, keys.aes), d);
        });
      });
    }).then(function (v) { r.text = v.b; r.replies = v.replies; r.type = v.y ? { y: v.y, l: v.l } : null; return r.text; }, function () { r.text = null; return null; });
  }
  // The text with the ticks set through a checklist link, and the replies below it.
  function whole(codec, d) {
    return Promise.all([codec.decode(d.content), NHC.openEntries(codec, d)]).then(function (x) {
      return { b: NHTasks.apply(x[0].b || '', d.checks), y: x[0].y, l: x[0].l, replies: x[1] };
    });
  }
  // A few at a time, so a big account doesn't flood the server.
  function loadTexts(list) {
    var queue = list.filter(function (r) { return r.text === undefined && readable(r); }), running = 0;
    return new Promise(function (done) {
      (function next() {
        if (!queue.length && !running) return done();
        while (running < 4 && queue.length) {
          running++;
          noteText(queue.shift()).then(function () { running--; next(); });
        }
      })();
    });
  }
  NH.$$('#groups [data-group]').forEach(function (b) {
    b.addEventListener('click', function () {
      group = b.dataset.group;
      NH.$$('#groups [data-group]').forEach(function (x) { x.setAttribute('aria-pressed', x === b); });
      if (needsText[group]) {
        ul.replaceChildren(h('li.muted', NH.t('dash.analyzing')));
        loadTexts(rows).then(draw);
      } else draw();
    });
  });

  // ---------- graph of [[wiki links]] ----------
  $('#graph-btn').addEventListener('click', function () {
    var dlg = $('#graph-dlg'), box = $('#graph-box');
    box.replaceChildren(h('p.muted', NH.t('dash.analyzing')));
    dlg.showModal();
    loadTexts(rows).then(function () { drawGraph(box); });
  });
  function drawGraph(box) {
    var nodes = rows.filter(function (r) { return r.text != null; }), index = {};
    nodes.forEach(function (r, i) { r.gi = i; if (name(r)) index[name(r).toLowerCase()] = r; });
    var edges = [];
    nodes.forEach(function (r) {
      ((r.text || '').match(/\[\[([^\[\]\n]{1,120})\]\]/g) || []).forEach(function (m) {
        var t = index[m.slice(2, -2).trim().toLowerCase()];
        if (t && t !== r) edges.push([r.gi, t.gi]);
      });
    });
    if (!edges.length) {
      var kids = [h('p.muted', NH.t('dash.graph_empty'))], locked = lockedTitles();
      if (locked) kids.push(h('p.muted.small', NH.t('dash.graph_locked', { n: locked })));
      return box.replaceChildren.apply(box, kids);
    }
    // A small force layout: repel all pairs, pull linked ones together.
    var W = 640, H = 420, P = nodes.map(function (r, i) {
      var a = 2 * Math.PI * i / nodes.length;
      return { x: W / 2 + 150 * Math.cos(a), y: H / 2 + 150 * Math.sin(a), dx: 0, dy: 0 };
    });
    for (var it = 0; it < 300; it++) {
      P.forEach(function (p) { p.dx = (W / 2 - p.x) * 0.01; p.dy = (H / 2 - p.y) * 0.01; });
      for (var i = 0; i < P.length; i++) for (var j = i + 1; j < P.length; j++) {
        var dx = P[i].x - P[j].x, dy = P[i].y - P[j].y, d2 = dx * dx + dy * dy + 0.01, f = 900 / d2;
        P[i].dx += dx * f; P[i].dy += dy * f; P[j].dx -= dx * f; P[j].dy -= dy * f;
      }
      edges.forEach(function (e) {
        var a = P[e[0]], b = P[e[1]], dx = b.x - a.x, dy = b.y - a.y;
        a.dx += dx * 0.02; a.dy += dy * 0.02; b.dx -= dx * 0.02; b.dy -= dy * 0.02;
      });
      P.forEach(function (p) { p.x = Math.max(20, Math.min(W - 20, p.x + Math.max(-8, Math.min(8, p.dx)))); p.y = Math.max(20, Math.min(H - 20, p.y + Math.max(-8, Math.min(8, p.dy)))); });
    }
    var NS = 'http://www.w3.org/2000/svg', svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);
    svg.setAttribute('class', 'graph');
    edges.forEach(function (e) {
      var l = document.createElementNS(NS, 'line');
      l.setAttribute('x1', P[e[0]].x); l.setAttribute('y1', P[e[0]].y); l.setAttribute('x2', P[e[1]].x); l.setAttribute('y2', P[e[1]].y);
      svg.appendChild(l);
    });
    nodes.forEach(function (r, i) {
      var a = document.createElementNS(NS, 'a'), c = document.createElementNS(NS, 'circle'), t = document.createElementNS(NS, 'text');
      a.setAttribute('href', rowHref(r));
      c.setAttribute('cx', P[i].x); c.setAttribute('cy', P[i].y); c.setAttribute('r', 7);
      t.setAttribute('x', P[i].x); t.setAttribute('y', P[i].y - 12);
      t.textContent = shownName(r);
      a.append(c, t);
      svg.appendChild(a);
    });
    box.replaceChildren(svg);
  }

  // The owner link when the key is known; a basic note's plain address otherwise.
  function rowHref(r) {
    if (r.k) return NH.noteURL(r.n.token, { k: r.k, a: r.a });
    return r.n.encrypted ? null : NH.noteURL(r.n.token, {});
  }

  // A note waiting for its Undo window to end is already gone from the list; Undo (or a failed delete) brings it back.
  NH.on('note-restored', function () { draw(); });
  NH.on('note-delete-failed', function () { draw(); });
  NH.on('note-deleted', function (tok) {
    rows = rows.filter(function (x) { return x.n.token !== tok; });
    allRows = allRows.filter(function (x) { return x.n.token !== tok; });
    delete selected[tok];
    drawLabelFilters();
  });
  // The first rows at once, the others in small parts: with thousands of notes the page must still answer to every key
  // in the search. A new draw drops what is left of the one before.
  var turn = 0;
  function fill(list, row) {
    var mine = turn, i = 0;
    (function part() {
      if (mine !== turn) return;
      var f = document.createDocumentFragment(), end = Math.min(list.length, i + (i ? 150 : 60)), first = !i;
      for (; i < end; i++) f.appendChild(row(list[i]));
      if (first) ul.replaceChildren(f); else ul.appendChild(f);
      if (i < list.length) setTimeout(part, 0);
    })();
  }
  function draw() {
    turn++;
    if (group === 'device') return drawDevice();
    var q = filter.value.trim().toLowerCase();
    if (!rows.length) {
      // Only an account with no notes at all hears "Write the first one": My notes lists encrypted notes too.
      ul.replaceChildren(h('li.empty', h('p.muted', NH.t('dash.empty')),
        h('a.btn.primary', { href: '/new' }, NH.icon('plus'), NH.t('dash.write_first'))));
      return;
    }
    var waiting = NH.pendingDeletes();
    var shown = sorted(rows.filter(function (r) {
      return waiting.indexOf(r.n.token) === -1 && GROUPS[group](r) && inFolder(r) && hasTag(r) &&
        (!q || shownName(r).toLowerCase().indexOf(q) !== -1 || r.n.token.toLowerCase().indexOf(q) !== -1);
    }));
    lastShown = shown;
    drawBulk();
    if (!shown.length) {
      // Never an empty list without a word: what matched nothing, and whether locked titles are the reason.
      var kids = [h('p.muted', q ? NH.t('dash.no_results', { q: filter.value.trim() }) : NH.t(folderF || tagF ? 'dash.label_empty' : 'dash.group_empty'))], locked = lockedTitles();
      if (locked && (q || needsText[group])) {
        kids.push(h('p.muted.small', NH.t(q ? 'dash.search_locked' : 'dash.group_locked', { n: locked })));
        if (!vault) kids.push(h('a.btn.sm', { href: unlockHref }, NH.icon('key'), NH.t('dash.vault_unlock')));
      }
      ul.replaceChildren(h('li.empty', kids));
      return;
    }
    fill(shown, function (r) {
      var n = r.n, info = NH.modeInfo[n.mode];
      var meta = [NH.t(n.encrypted ? 'pill.encrypted' : 'pill.public'), info.label, NH.t('meta.changed', { ago: NH.ago(n.updated) })];
      if (n.password) meta.splice(1, 0, NH.t('pill.password')); // a lock on a basic note, a second password on an encrypted one
      if (n.frozen) meta.unshift(NH.t('meta.snapshot'));
      if (n.expires) meta.push(NH.t('meta.disappears', { ago: NH.ago(n.expires) }));
      if (n.max_views) meta.push(NH.t('meta.opened', { n: n.views, max: n.max_views }));
      if (r.locked) meta.push(NH.t('dash.state_' + r.why));
      var href = rowHref(r);
      // A lock before an encrypted note's title: in the one list it tells private notes from basic ones at a glance.
      var title = h('b' + (r.locked && n.encrypted ? '.locked-title' : ''), n.encrypted ? NH.icon('lock', 'lock-ico') : null, shownName(r));
      var link = h(href ? 'a.note-link' : 'div.note-link', href ? { href: href } : null, title, h('small.muted', '/' + n.token + ' · ' + meta.join(' · ')));
      var labelRow = labelChips(n);
      if (href && r.p) link.addEventListener('click', function () {
        try { sessionStorage.setItem('nh_pw_' + n.token, r.p); } catch (x) {}
      });
      var acts = h('span.btn-row');
      if (href) {
        var copy = h('button.btn.sm', { type: 'button', title: NH.t('dash.copy_link', { mode: info.label }) }, NH.icon('copy'), NH.t('dash.link'));
        // A basic note's read link is just its address; the key matters for encrypted notes and for writing.
        copy.addEventListener('click', function () {
          var keyed = !!r.k && (n.encrypted || n.mode !== 'read');
          NH.copy(NH.noteURL(n.token, keyed ? { k: r.k } : {}), NH.t('js.link_copied'));
          if (keyed) NH.toast(NH.t('copy.key_hint'));
        });
        acts.appendChild(copy);
      }
      if (!n.encrypted && !n.frozen) {
        var ownerHref = r.k && r.a ? NH.noteURL(n.token, { k: r.k, a: r.a, edit: '1' }) : null;
        var edit = ownerHref ? h('a.btn.sm', { href: ownerHref }, NH.icon('edit'), NH.t('dash.edit')) : h('button.btn.sm', { type: 'button' }, NH.icon('edit'), NH.t('dash.edit'));
        if (!ownerHref) edit.addEventListener('click', function () { takeover(r, edit); });
        acts.appendChild(edit);
      }
      var del = h('button.icon-btn.sm', { type: 'button', title: NH.t('common.delete'), 'aria-label': NH.t('dash.delete_note') }, NH.icon('trash'));
      del.addEventListener('click', function () {
        // The question and the red button both name the note: by title, or by its address when it has none here.
        NH.confirm(NH.t('dash.confirm_delete', { title: name(r) || '/' + n.token }), { danger: true, subject: name(r) || '/' + n.token, anchor: del }).then(function (ok) {
          if (!ok) return;
          // Hidden now, deleted once Undo is no longer offered (app.js).
          NH.deleteLater({ token: n.token, headers: r.a ? { 'X-Admin': r.a } : {}, title: name(r) });
          draw();
        });
      });
      acts.appendChild(del);
      // A tick box to pick the note for the actions on many notes (move, tags, export, delete).
      var pick = h('input', { type: 'checkbox', 'aria-label': NH.t('bulk.pick', { title: shownName(r) }) });
      pick.checked = !!selected[n.token];
      pick.addEventListener('change', function () { if (pick.checked) selected[n.token] = r; else delete selected[n.token]; row.classList.toggle('picked', pick.checked); drawBulk(); if (pick.checked) row.scrollIntoView({ block: 'nearest' }); });
      var body = h('div.note-main', link, labelRow);
      // On a phone two or more actions get a line of their own, so the title keeps the width (app.css).
      var row = h('li.note-row' + (acts.children.length > 1 ? '.acts-below' : '') + (pick.checked ? '.picked' : ''), h('label.pick', pick), h('span.mode-ico', { title: info.label }, NH.icon(n.frozen ? 'snow' : info.icon)), body, acts);
      return row;
    });
  }


  // ---------- folders and tags ----------
  // The owner's own way to sort notes. Kept on the server beside the note as plain text (labels.go), also for
  // encrypted notes: the dialog says so where the names are typed.
  var folderSel = $('#folder-filter'), tagSel = $('#tag-filter'), folderF = '', tagF = '', selected = {}, lastShown = [];
  function inFolder(r) { return !folderF || (folderF === '\u0000' ? !r.n.folder : r.n.folder === folderF); }
  function hasTag(r) { return !tagF || (r.n.tags || []).some(function (t) { return t.toLowerCase() === tagF.toLowerCase(); }); }
  function allLabels() {
    var folders = {}, tags = {};
    rows.forEach(function (r) {
      if (r.n.folder) folders[r.n.folder] = (folders[r.n.folder] || 0) + 1;
      (r.n.tags || []).forEach(function (t) { var k = t.toLowerCase(); tags[k] = tags[k] || { name: t, n: 0 }; tags[k].n++; });
    });
    var coll = function (a, b) { return a.localeCompare(b, document.documentElement.lang || undefined, { sensitivity: 'base' }); };
    return { folders: Object.keys(folders).sort(coll).map(function (f) { return { name: f, n: folders[f] }; }),
      tags: Object.keys(tags).map(function (k) { return tags[k]; }).sort(function (a, b) { return coll(a.name, b.name); }) };
  }
  // The two filters appear once the account has a folder or a tag; a filter whose folder or tag is gone resets.
  function drawLabelFilters() {
    var l = allLabels();
    if (!l.folders.some(function (f) { return f.name === folderF; }) && folderF !== '\u0000') folderF = '';
    if (!l.tags.some(function (t) { return t.name.toLowerCase() === tagF.toLowerCase(); })) tagF = '';
    folderSel.replaceChildren.apply(folderSel, [h('option', { value: '' }, NH.t('labels.all_folders'))].concat(
      l.folders.map(function (f) { return h('option', { value: f.name }, f.name + ' (' + f.n + ')'); }),
      l.folders.length ? [h('option', { value: '\u0000' }, NH.t('labels.no_folder'))] : []));
    tagSel.replaceChildren.apply(tagSel, [h('option', { value: '' }, NH.t('labels.all_tags'))].concat(
      l.tags.map(function (t) { return h('option', { value: t.name }, '#' + t.name + ' (' + t.n + ')'); })));
    folderSel.value = folderF;
    tagSel.value = tagF;
    folderSel.parentNode.hidden = !l.folders.length;
    tagSel.parentNode.hidden = !l.tags.length;
  }
  folderSel.addEventListener('change', function () { folderF = folderSel.value; draw(); });
  tagSel.addEventListener('change', function () { tagF = tagSel.value; draw(); });
  // A note's folder and tags under its title; a tag shows the notes with that tag, the folder the notes in it.
  function labelChips(n) {
    if (!n.folder && !(n.tags || []).length) return null;
    var kids = [];
    if (n.folder) {
      var f = h('button.label-chip.folder', { type: 'button', title: NH.t('labels.show_folder', { name: n.folder }) }, NH.icon('folder'), n.folder);
      f.addEventListener('click', function () { folderF = n.folder; folderSel.value = folderF; draw(); });
      kids.push(f);
    }
    (n.tags || []).forEach(function (t) {
      var c = h('button.label-chip', { type: 'button', title: NH.t('labels.show_tag', { name: t }) }, '#' + t);
      c.addEventListener('click', function () { tagF = t; tagSel.value = tagF; draw(); });
      kids.push(c);
    });
    return h('div.label-row', kids);
  }

  // ---------- actions on many notes ----------
  var bar = $('#bulk-bar');
  function picked() {
    var waiting = NH.pendingDeletes();
    return Object.keys(selected).map(function (t) { return selected[t]; }).filter(function (r) { return rows.indexOf(r) !== -1 && waiting.indexOf(r.n.token) === -1; });
  }
  function drawBulk() {
    var list = picked(), shownPicked = lastShown.filter(function (r) { return selected[r.n.token]; }).length;
    bar.hidden = !list.length;
    $('#bulk-count').textContent = NH.t('bulk.count', { n: list.length });
    var all = $('#bulk-all');
    all.checked = lastShown.length > 0 && shownPicked === lastShown.length;
    all.indeterminate = shownPicked > 0 && shownPicked < lastShown.length;
    placeBulk();
  }
  // The bar floats over the list. Its height is room the list keeps free under a row that is ticked or reached with
  // the keyboard, and messages (the toasts) go above the bar, wherever scrolling has put it.
  function placeBulk() {
    var css = document.documentElement.style;
    if (bar.hidden) { css.removeProperty('--bulk-h'); css.removeProperty('--bulk-top'); return; }
    var box = bar.getBoundingClientRect();
    css.setProperty('--bulk-h', Math.ceil(box.height) + 'px');
    css.setProperty('--bulk-top', Math.max(0, Math.ceil(innerHeight - box.top)) + 'px');
  }
  window.addEventListener('scroll', placeBulk, { passive: true });
  window.addEventListener('resize', placeBulk);
  $('#bulk-all').addEventListener('change', function () {
    var on = this.checked;
    lastShown.forEach(function (r) { if (on) selected[r.n.token] = r; else delete selected[r.n.token]; });
    draw();
  });
  $('#bulk-clear').addEventListener('click', function () { selected = {}; draw(); });
  function bulkLabel(body) {
    var list = picked();
    body.action = 'label';
    return NH.bulkParts(list.map(function (r) { return r.n.token; })).reduce(function (p, part) {
      return p.then(function () { return NH.api('POST', '/api/me/notes/bulk', Object.assign({}, body, { tokens: part })); });
    }, Promise.resolve()).then(function () {
      // The server answered with the whole change: apply the same rule here, so the list does not have to reload.
      list.forEach(function (r) {
        if (body.folder !== undefined) r.n.folder = body.folder;
        var drop = (body.remove_tags || []).map(function (t) { return t.toLowerCase(); }), tags = (r.n.tags || []).filter(function (t) { return drop.indexOf(t.toLowerCase()) === -1; });
        (body.add_tags || []).forEach(function (t) { if (!tags.some(function (x) { return x.toLowerCase() === t.toLowerCase(); })) tags.push(t); });
        r.n.tags = tags;
      });
      drawLabelFilters();
      draw();
      return list.length;
    });
  }
  // One dialog for both: "Move to folder" (a name, or none) and "Tags" (add some, take some off).
  var ldlg = $('#label-dlg'), lform = $('#label-form'), lerr = $('#label-err'), lmode = '';
  function openLabels(mode) {
    var list = picked();
    if (!list.length) return;
    lmode = mode;
    lform.reset();
    lerr.classList.add('hide');
    $('#label-h').textContent = NH.t(mode === 'move' ? 'labels.move_h' : 'labels.tags_h', { n: list.length });
    $('#label-move').hidden = mode !== 'move';
    $('#label-tags').hidden = mode === 'move';
    var l = allLabels();
    $('#folder-list').replaceChildren.apply($('#folder-list'), l.folders.map(function (f) { return h('option', { value: f.name }); }));
    $('#tag-list').replaceChildren.apply($('#tag-list'), l.tags.map(function (t) { return h('option', { value: t.name }); }));
    if (mode === 'move') {
      var same = list.every(function (r) { return r.n.folder === list[0].n.folder; });
      $('#label-folder').value = same ? list[0].n.folder || '' : '';
    } else {
      // Tags already on the picked notes, each with a box to take it off them.
      var on = {};
      list.forEach(function (r) { (r.n.tags || []).forEach(function (t) { var k = t.toLowerCase(); on[k] = on[k] || { name: t, n: 0 }; on[k].n++; }); });
      var have = Object.keys(on).map(function (k) { return on[k]; });
      $('#label-have').hidden = !have.length;
      $('#label-have-list').replaceChildren.apply($('#label-have-list'), have.map(function (t) {
        return h('label.check-row', h('input', { type: 'checkbox', value: t.name }), NH.t('labels.remove_tag', { name: t.name, n: t.n }));
      }));
    }
    // Plain text on the server, also for private notes: said where the names are typed.
    $('#label-plain').hidden = !list.some(function (r) { return r.n.encrypted; });
    ldlg.showModal();
    (mode === 'move' ? $('#label-folder') : $('#label-add')).focus();
  }
  lform.addEventListener('submit', function (e) {
    e.preventDefault();
    var body = {};
    if (lmode === 'move') body.folder = $('#label-folder').value.trim().replace(/\s+/g, ' ');
    else {
      body.add_tags = $('#label-add').value.split(',').map(function (t) { return t.trim().replace(/^#+/, ''); }).filter(Boolean);
      body.remove_tags = NH.$$('#label-have-list input:checked').map(function (c) { return c.value; });
      if (!body.add_tags.length && !body.remove_tags.length) return ldlg.close();
    }
    var go = lform.querySelector('[type=submit]');
    go.disabled = true;
    bulkLabel(body).then(function (n) {
      ldlg.close();
      NH.toast(lmode === 'move' ? (body.folder ? NH.t('labels.moved', { n: n, name: body.folder }) : NH.t('labels.unfiled', { n: n })) : NH.t('labels.tagged', { n: n }), 'ok');
    }, function (x) { lerr.textContent = x.message; lerr.classList.remove('hide'); }).finally(function () { go.disabled = false; });
  });
  $('#bulk-move').addEventListener('click', function () { openLabels('move'); });
  $('#bulk-tag').addEventListener('click', function () { openLabels('tags'); });
  $('#bulk-export').addEventListener('click', function () { exportRows(picked(), this); });
  $('#bulk-delete').addEventListener('click', function () {
    var list = picked(), btn = this;
    if (!list.length) return;
    NH.confirm(NH.t('bulk.confirm_delete', { n: list.length }), { danger: true, ok: NH.t('bulk.delete_n', { n: list.length }), anchor: btn }).then(function (ok) {
      if (!ok) return;
      // Hidden now, deleted together once Undo is no longer offered (app.js).
      NH.deleteLater({ tokens: list.map(function (r) { return r.n.token; }) });
      selected = {};
      draw();
    });
  });

  // Edit a basic note whose owner link nobody here has (vault closed, or after a reset): after asking, the account's
  // session gives the note new editing keys (takeover.go). Older owner links and edit links given to others stop working.
  //
  // A basic note with a password stays locked: the owner chooses a NEW password here (a vault reset takes the old one
  // away, and the owner's own session is enough to prove who owns the note). Everybody else still needs it.
  function takeover(r, btn) {
    var n = r.n;
    if (n.password) return takeoverLocked(r, btn);
    NH.confirm(NH.t('dash.takeover_h') + ' ' + NH.t('dash.takeover_p'), { anchor: btn }).then(function (ok) {
      if (!ok) return;
      btn.disabled = true;
      var admin = NHC.newKey(), k = NHC.newKey();
      NH.api('GET', '/api/n/' + encodeURIComponent(n.token)).then(function (meta) {
        return NHC.noteKeys(k, '', meta.salt || '');
      }).then(function (keys) {
        return NH.api('POST', '/api/me/notes/' + encodeURIComponent(n.token) + '/takeover', { admin: admin, write: keys.write });
      }).then(function () { return finishTakeover(r, k, admin, ''); })
        .catch(function (x) { btn.disabled = false; if (x) NH.toast(x.message, 'err'); });
    });
  }
  function finishTakeover(r, k, admin, pw) {
    var n = r.n;
    NH.recent.add({ token: n.token, k: k, a: admin, t: name(r) || '', created: n.created, expires: n.expires, p: !!pw });
    // With the vault open the new keys go into it, so the account's other devices get them too (and do not
    // take the note over again, which would cut this one off). Then this browser needs no copy of its own.
    var sealed = vault ? vault.seal({ t: name(r) || '', k: k, a: admin, p: pw }).then(function (blob) {
      return NH.api('POST', '/api/n/' + encodeURIComponent(n.token) + '/claim', { owner_blob: blob }, { 'X-Admin': admin });
    }).then(function () { NH.recent.remove(n.token); }, function () {}) : Promise.resolve();
    return sealed.then(function () {
      // The note page asks for the password; hand it over without putting it in the address.
      if (pw) try { sessionStorage.setItem('nh_pw_' + n.token, pw); } catch (x) {}
      location.href = NH.noteURL(n.token, { k: k, a: admin, edit: '1' });
    });
  }
  function takeoverLocked(r, btn) {
    var n = r.n, dlg = $('#takeover-dlg'), form = $('#takeover-form'), pw = $('#takeover-pw'), err = $('#takeover-err');
    err.classList.add('hide');
    form.reset();
    dlg.showModal();
    pw.focus();
    form.onsubmit = function (e) {
      e.preventDefault();
      var go = form.querySelector('[type=submit]'), pass = pw.value;
      if (!pass) return;
      go.disabled = true;
      err.classList.add('hide');
      var admin = NHC.newKey(), k = NHC.newKey(), salt = NHC.newSalt();
      NHC.passwordKeys(pass, salt).then(function (keys) {
        return NH.api('POST', '/api/me/notes/' + encodeURIComponent(n.token) + '/takeover', { admin: admin, write: keys.write, salt: salt });
      }).then(function () { dlg.close(); return finishTakeover(r, k, admin, pass); })
        .catch(function (x) { go.disabled = false; err.textContent = x && x.message || NH.t('err.takeover_failed'); err.classList.remove('hide'); });
    };
  }

  // "On this device": the owner links this browser remembers, which is where a
  // note made without signing in (or before the vault was open) lives until it
  // is added to the account.
  function drawDevice() {
    var mine = {};
    allRows.forEach(function (r) { mine[r.n.token] = true; });
    var list = NH.recent.all(), kids = [h('li.muted.small.device-hint', NH.t('dash.device_hint'))];
    if (!list.length) kids.push(h('li.empty', h('p.muted', NH.t('dash.device_empty'))));
    list.forEach(function (n) {
      var gone = n.expires && n.expires < now(), inAccount = !!mine[n.token];
      var meta = [NH.ago(n.created)];
      if (gone) meta.push(NH.t('new.expired'));
      if (inAccount) meta.push(NH.t('dash.in_account'));
      if (n.p) meta.push(NH.t('new.has_password'));
      var acts = h('span.btn-row');
      if (vault && n.a && !inAccount && !gone) {
        var add = h('button.btn.sm.primary', { type: 'button' }, NH.icon('plus'), NH.t('dash.claim_one'));
        add.addEventListener('click', function () { add.disabled = true; claimAll([n]).then(afterClaim); });
        acts.appendChild(add);
      }
      var rm = h('button.icon-btn.sm', { type: 'button', title: NH.t('new.forget_one'), 'aria-label': NH.t('new.forget_one') }, NH.icon('x'));
      rm.addEventListener('click', function () { NH.recent.remove(n.token); drawDevice(); offerClaim(); });
      acts.appendChild(rm);
      kids.push(h('li.note-row' + (acts.children.length > 1 ? '.acts-below' : '') + (gone ? '.gone' : ''), h('span.mode-ico', NH.icon('phone')),
        h('a.note-link', { href: NH.noteURL(n.token, { k: n.k, a: n.a }) }, h('b', n.t || NH.t('common.untitled')), h('small.muted', '/' + n.token + ' · ' + meta.join(' · '))),
        acts));
    });
    ul.replaceChildren.apply(ul, kids);
  }

  // A note the vault opened needs no second copy of its key in this browser (lists from before kept one).
  function opened(n, v) {
    if (NH.recent.all().some(function (x) { return x.token === n.token && x.k === v.k; })) NH.recent.remove(n.token);
    return { n: n, title: v.t, k: v.k, a: v.a, p: v.p };
  }
  NH.myNotes().then(function (notes) {
    return Promise.all(notes.map(function (n) {
      if (!n.encrypted) {
        // A basic note never needs the vault: named from its own text, linked by its address. The owner link is
        // known when the vault opens it or this device remembers it; otherwise Edit takes the note over (takeover()).
        var rec = NH.recent.all().filter(function (x) { return x.token === n.token; })[0] || {};
        var plain = { n: n, k: rec.k, a: rec.a };
        if (!n.blob || !vault) return plain;
        return vault.open(n.blob).then(function (v) { return opened(n, v); }, function () { return plain; });
      }
      if (!n.blob) return { n: n, locked: true, why: 'nokey' };
      if (!vault) return { n: n, locked: true, why: 'closed' };
      return vault.open(n.blob).then(function (v) { return opened(n, v); },
        function () { return { n: n, locked: true, why: 'mismatch' }; });
    }));
  }).then(function (r) {
    allRows = r;
    var enc = r.filter(function (x) { return x.n.encrypted; });
    encCount = enc.length;
    rows = basicView ? r : enc;
    if (basicView) vaultState();
    drawLabelFilters();
    // A vault that opens none of the blobs it should: the key in this browser
    // is not the one these notes were sealed with. Say so instead of staying quiet.
    var sealed = rows.filter(function (x) { return x.n.blob; });
    if (!basicView && vault && sealed.length && sealed.every(function (x) { return x.why === 'mismatch'; })) {
      var again = h('button.btn.sm', { type: 'button' }, NH.icon('key'), NH.t('dash.vault_enter_again'));
      again.addEventListener('click', enterAgain);
      var kids = [NH.icon('lock'), h('span', NH.t('dash.vault_mismatch')), again];
      // A HOP ID account that lost its vault key and has no recovery code can start again (security page).
      if (document.body.dataset.sso) kids.push(h('a.btn.sm', { href: '/security#reset' }, NH.t('reset.link')));
      $('#vault-mismatch').replaceChildren.apply($('#vault-mismatch'), kids);
      $('#vault-mismatch').classList.remove('hide');
    }
    draw();
    offerClaim(); offerReseal(); // also in My notes: that is where people land after signing up
  }, function (x) {
    ul.replaceChildren(h('li.muted', x.message));
  });
  filter.addEventListener('input', draw);

  // ---------- backup: export / import (keep the file in your own storage) ----------
  // Decrypted here; the file holds the notes' text and links, so keep it safe.
  $('#export-btn').addEventListener('click', function () { exportRows(rows, this); });
  // The whole list, or the notes picked with their tick boxes.
  function exportRows(from, btn) {
    var list = from.filter(readable), locked = from.length - list.length;
    if (!list.length) return NH.toast(locked ? NH.t('dash.export_locked', { n: locked }) : NH.t('dash.export_none'), locked ? 'err' : '');
    btn.disabled = true;
    NH.toast(NH.t('dash.analyzing'));
    loadTexts(list).then(function () {
      var notes = list.filter(function (r) { return r.text != null; }).map(function (r) {
        return { title: name(r), body: r.text, type: r.type || undefined, created: r.n.created, updated: r.n.updated,
          replies: r.replies && r.replies.length ? r.replies.map(function (e) { return e.broken ? { name: '', text: NH.t(e.inbox ? 'entry.broken_inbox' : 'entry.broken'), created: e.created } : { name: e.n, text: e.b, created: e.created }; }) : undefined,
          folder: r.n.folder || undefined, tags: r.n.tags && r.n.tags.length ? r.n.tags : undefined,
          link: r.k ? NH.noteURL(r.n.token, { k: r.k }) : NH.noteURL(r.n.token, {}), admin: r.a ? NH.noteURL(r.n.token, { k: r.k, a: r.a }) : '' };
      });
      var skipped = from.length - notes.length;
      if (!notes.length) return NH.toast(NH.t('dash.export_locked', { n: skipped }), 'err');
      var blob = new Blob([JSON.stringify({ format: 'notehop-export', version: 1, exported: Math.floor(now()), notes: notes }, null, 1)], { type: 'application/json' });
      var a = h('a', { href: URL.createObjectURL(blob), download: 'notehop-' + new Date().toISOString().slice(0, 10) + '.json' });
      document.body.appendChild(a);
      a.click();
      a.remove();
      NH.toast(NH.t('dash.exported', { n: notes.length }), 'ok');
      // Never a silent subset: say how many rows the file does not have.
      if (skipped) NH.toast(NH.t(vault ? 'dash.export_skipped' : 'dash.export_skipped_locked', { n: skipped }));
    }).finally(function () { btn.disabled = false; });
  }
  // The new notes' keys go into the vault and nowhere else: without it they could never be opened again.
  $('#import-file').addEventListener('click', function (e) {
    if (vault) return;
    e.preventDefault();
    NH.toast(NH.t('dash.import_locked'), 'err');
  });
  $('#import-file').addEventListener('change', function () {
    var file = this.files[0];
    this.value = '';
    if (!file) return;
    file.text().then(function (txt) {
      // A file that is not JSON gets the same plain answer as any other wrong file, never the parser's message.
      var data;
      try { data = JSON.parse(txt); } catch (e) { data = null; }
      if (!data || data.format !== 'notehop-export' || !Array.isArray(data.notes)) throw new Error(NH.t('dash.import_bad'));
      return NH.confirm(NH.t('dash.import_confirm', { n: data.notes.length }), { ok: NH.t('dash.import') }).then(function (ok) { return ok ? importNotes(data.notes) : null; });
    }).catch(function (x) { NH.toast(x.message || NH.t('dash.import_bad'), 'err'); });
  });
  // One at a time: new notes, new keys, encrypted here like any new note. A line above the list counts along, and at
  // the end the page says how many notes came in and how many did not.
  function importNotes(notes) {
    var line = h('p.alert.info', { role: 'status' }), labels = {}, failed = 0, why = '', leave = function (e) { e.preventDefault(); e.returnValue = ''; };
    ul.parentNode.insertBefore(line, ul);
    window.addEventListener('beforeunload', leave);
    return notes.reduce(function (p, n, i) {
      return p.then(function (count) {
        line.textContent = NH.t('dash.importing', { n: i + 1, max: notes.length });
        // A row that is not an object (null, a number) is skipped instead of stopping the whole import.
        if (!n || typeof n !== 'object') { failed++; return count; }
        var k = NHC.newKey(), admin = NHC.newKey(), title = String(n.title || '').slice(0, 200);
        return NHC.noteKeys(k, '', '').then(function (keys) {
          // A note type from the backup is kept only if it is one we know.
          var y = n.type && /^(plain|code|web)$/.test(n.type.y) ? { y: n.type.y, l: String(n.type.l || '').slice(0, 32) } : {};
          if (y.y !== 'code') delete y.l;
          // Replies come back as text below the note, each with its name and date: a new reply would carry today's.
          var body = String(n.body || '') + NH.repliesText((Array.isArray(n.replies) ? n.replies : []).filter(function (e) { return e && typeof e === 'object'; })
            .map(function (e) { return { n: String(e.name || ''), b: String(e.text || ''), created: +e.created || 0 }; }));
          return Promise.all([NHC.codec(true, keys.aes).encode(Object.assign({ t: title, b: body }, y)), vault ? vault.seal({ t: title, k: k, a: admin, p: '' }) : '']).then(function (r) {
            return NH.apiWait('POST', '/api/notes', { encrypted: true, password: false, salt: '', content: r[0], mode: 'read', admin: admin, write: keys.write, owner_blob: r[1] });
          });
        }).then(function (made) {
          // The folder and tags from the backup come back too (an export carries them): notes with the same ones together.
          var tags = Array.isArray(n.tags) ? n.tags.map(String).slice(0, 10) : [], folder = typeof n.folder === 'string' ? n.folder : '';
          if (made && made.token && (folder || tags.length)) {
            var key = JSON.stringify([folder, tags]);
            (labels[key] = labels[key] || { action: 'label', tokens: [], folder: folder, add_tags: tags }).tokens.push(made.token);
          }
          return count + 1;
        }).catch(function (x) { failed++; why = why || x.message; return count; });
      });
    }, Promise.resolve(0)).then(function (count) {
      return Object.keys(labels).reduce(function (p, key) {
        var all = labels[key], parts = [];
        for (var i = 0; i < all.tokens.length; i += 500) parts.push(Object.assign({}, all, { tokens: all.tokens.slice(i, i + 500) }));
        return parts.reduce(function (q, part) {
          return q.then(function () { return NH.apiWait('POST', '/api/me/notes/bulk', part).catch(function () {}); });
        }, p);
      }, Promise.resolve()).then(function () {
        window.removeEventListener('beforeunload', leave);
        if (!failed) {
          line.remove();
          NH.toast(NH.t('dash.imported', { n: count }), 'ok');
          return reload();
        }
        // Not reloaded: the line with what went wrong stays until it is read.
        line.className = 'alert warn';
        line.replaceChildren(NH.t('dash.imported', { n: count }) + ' ' + NH.t('dash.import_failed', { n: failed }) + (why ? ' ' + why : '') + ' ',
          h('button.btn.sm', { type: 'button', onclick: function () { location.reload(); } }, NH.t('dash.import_show')));
      });
    });
  }

  // ---------- keys this device holds for notes the account lacks ----------
  // Each note is claimed with the owner link this browser remembers. A note
  // that no longer exists (404) is forgotten here, so the offer can't come back
  // for it; nothing reloads when nothing was added.
  function claimAll(list) {
    return Promise.all(list.map(function (n) {
      return NH.recent.claim(n, vault).then(function () { NH.recent.remove(n.token); return 'added'; },
        function (x) { if (x.status === 404) { NH.recent.remove(n.token); return 'gone'; } return 'failed'; });
    })).then(function (res) {
      var out = { added: 0, gone: 0, failed: 0 };
      res.forEach(function (k) { out[k]++; });
      return out;
    });
  }
  function afterClaim(res) {
    if (res.gone) NH.toast(NH.t('dash.claim_gone', { n: res.gone }));
    if (res.failed) NH.toast(NH.t('dash.claim_failed'), 'err');
    if (res.added) { NH.toast(NH.t('dash.claimed', { n: res.added }), 'ok'); return reload(); }
    offerClaim();
    if (group === 'device') drawDevice();
  }
  // Notes made on this device before signing in: not in the account yet.
  function offerClaim() {
    var box = $('#claim');
    if (!vault) return box.classList.add('hide');
    var mine = {};
    allRows.forEach(function (r) { mine[r.n.token] = true; });
    var loose = NH.recent.all().filter(function (n) { return n.a && !mine[n.token] && !(n.expires && n.expires < now()); });
    box.classList.toggle('hide', !loose.length);
    if (!loose.length) return;
    var btn = h('button.btn.sm.primary', { type: 'button' }, NH.icon('plus'), NH.t('dash.claim_btn'));
    box.replaceChildren(NH.icon('key'), h('span', NH.t('dash.claim', { n: loose.length })), btn);
    btn.addEventListener('click', function () { btn.disabled = true; claimAll(loose).then(afterClaim); });
  }
  // Notes in the account whose key never reached the vault (made while it was
  // closed): this device still has the owner link, so the key can be sealed now.
  function offerReseal() {
    var box = $('#reseal'), hint = $('#nokey');
    var rec = {};
    NH.recent.all().forEach(function (n) { if (n.a && n.k) rec[n.token] = n; });
    var nokey = rows.filter(function (r) { return r.locked && r.why === 'nokey' && r.n.encrypted; });
    var fixable = vault ? nokey.filter(function (r) { return rec[r.n.token]; }) : [];
    box.classList.toggle('hide', !fixable.length);
    hint.classList.toggle('hide', !vault || nokey.length === fixable.length);
    if (vault && nokey.length > fixable.length) hint.replaceChildren(NH.icon('key'), h('span', NH.t('dash.nokey_hint', { n: nokey.length - fixable.length })));
    if (!fixable.length) return;
    var btn = h('button.btn.sm.primary', { type: 'button' }, NH.icon('key'), NH.t('dash.reseal_btn'));
    box.replaceChildren(NH.icon('key'), h('span', NH.t('dash.reseal', { n: fixable.length })), btn);
    btn.addEventListener('click', function () {
      btn.disabled = true;
      claimAll(fixable.map(function (r) { return Object.assign({}, rec[r.n.token], { t: rec[r.n.token].t || r.n.title || '' }); })).then(function (res) {
        if (res.added) { NH.toast(NH.t('dash.resealed', { n: res.added }), 'ok'); return reload(); }
        NH.toast(NH.t('dash.claim_failed'), 'err');
        btn.disabled = false;
      });
    });
  }
})();

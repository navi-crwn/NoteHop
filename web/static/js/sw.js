// NoteHop service worker: the app opens offline, and notes opened before
// can be read offline. What's kept is what the server sends — ciphertext for
// encrypted notes. The browser does pass a page's address on with its key
// (#k=, for the owner #a= too), so pages are kept without that part.
// Self-destructing notes are never kept. Served as /sw.js with the asset
// version filled in, so each release starts a fresh cache.
'use strict';
var VERSION = '__VERSION__', SHELL = 'nh-shell-' + VERSION, DATA = 'nh-data';

self.addEventListener('install', function (e) {
  e.waitUntil(caches.open(SHELL).then(function (c) { return c.addAll(['/offline']); }).then(function () { return self.skipWaiting(); }));
});
self.addEventListener('activate', function (e) {
  e.waitUntil(caches.keys().then(function (keys) {
    return Promise.all(keys.filter(function (k) { return k !== SHELL && k !== DATA; }).map(function (k) { return caches.delete(k); }));
  }).then(function () { return self.clients.claim(); }));
});

// Pages that are never kept: sign-in steps, and the plain-text and mock-API
// addresses, which serve a public note's text (and use up a burn note's view).
var NEVER_KEEP = /^\/(auth|logout|raw|mock|in)(\/|$)/;

function json(obj, status) {
  return new Response(JSON.stringify(obj), { status: status || 200, headers: { 'Content-Type': 'application/json' } });
}

// A connection can be there and say nothing: a train, a hotel's Wi-Fi. After WAIT the stored copy is shown, if there is
// one; without one the request goes on. The answer, should it still come, is kept for the next time. A note needs three
// requests, so after one that got no answer the following ones wait only a moment.
var WAIT = 4000, GIVE_UP = 20000, silentAt = 0;
function orStored(e, answer, stored) {
  e.waitUntil(answer.catch(function () {}));
  return new Promise(function (done, fail) {
    var timer = setTimeout(function () {
      silentAt = Date.now();
      stored().then(function (hit) { if (hit) done(hit); });
    }, Date.now() - silentAt < 30000 ? 600 : WAIT);
    answer.then(function (res) { silentAt = 0; clearTimeout(timer); done(res); }, function (err) {
      clearTimeout(timer);
      stored().then(function (hit) { if (hit) done(hit); else fail(err); }, fail);
    });
  });
}

self.addEventListener('fetch', function (e) {
  var req = e.request, url = new URL(req.url);
  if (url.origin !== location.origin) return;
  var open = req.method === 'POST' && url.pathname.match(/^\/api\/n\/([^/]+)\/open$/);
  if (open) return e.respondWith(openNote(e, '/__open/' + open[1]));
  if (req.method !== 'GET') return;
  var meta = url.pathname.match(/^\/api\/n\/([^/]+)$/);
  if (meta) return e.respondWith(networkFirst(e, DATA, '/__meta/' + meta[1]));
  if (url.pathname.indexOf('/api/') === 0 || url.pathname === '/sw.js') return;
  // Sign-in and sign-out steps go straight to the server: passed on from here they would look like this site's own
  // requests, and the server decides by where they come from.
  if (url.pathname.indexOf('/auth/') === 0) return;
  // Versioned files never change: cache first.
  if (url.pathname.indexOf('/static/') === 0 || url.pathname.indexOf('/i18n/') === 0) {
    return e.respondWith(caches.match(req).then(function (hit) {
      return hit || fetch(req).then(function (res) {
        // Only whole responses: cache.put() rejects a 206 (a Range request).
        if (res.status === 200) { var copy = res.clone(); caches.open(SHELL).then(function (c) { c.put(req, copy); }); }
        return res;
      });
    }));
  }
  if (req.mode === 'navigate') {
    var offline = function () { return caches.match('/offline'); };
    e.respondWith(Promise.race([orStored(e, fetch(req).then(function (res) {
      if (res.status === 200 && !NEVER_KEEP.test(url.pathname)) { var copy = res.clone(); caches.open(SHELL).then(function (c) { c.put(url.origin + url.pathname + url.search, copy); }); }
      return res;
    }), function () {
      return caches.match(url.origin + url.pathname, { ignoreSearch: true, ignoreVary: true });
    }).catch(offline), new Promise(function (done) { setTimeout(function () { offline().then(done); }, GIVE_UP); })]));
  }
});

function networkFirst(e, cache, key) {
  return orStored(e, fetch(e.request).then(function (res) {
    if (res.ok) { var copy = res.clone(); caches.open(cache).then(function (c) { c.put(key, copy); }); }
    else if (res.status === 404) caches.open(cache).then(function (c) { c.delete(key); });
    return res;
  }), function () {
    return caches.open(cache).then(function (c) { return c.match(key); });
  }).catch(function () { return json({ error: 'offline', code: 'err.network' }, 503); });
}

function openNote(e, key) {
  return orStored(e, fetch(e.request.clone()).then(function (res) {
    if (res.ok) {
      res.clone().json().then(function (d) {
        return caches.open(DATA).then(function (c) {
          if (d.max_views > 0 || d.burned) return c.delete(key); // never keep self-destructing notes
          // A basic note with a password is plain text here: offline it would open without the password. Keep none.
          if (d.password && !d.encrypted) return c.delete(key);
          d.offline_saved = Math.floor(Date.now() / 1000);
          return c.put(key, json(d));
        });
      }).catch(function () {});
    } else if (res.status === 404) caches.open(DATA).then(function (c) { c.delete(key); });
    return res;
  }), function () {
    return caches.open(DATA).then(function (c) { return c.match(key); }).then(function (hit) {
      return hit && hit.json().then(function (d) { d.offline = true; return json(d); });
    });
  }).catch(function () { return json({ error: 'offline', code: 'err.network' }, 503); });
}

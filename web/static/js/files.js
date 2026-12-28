// Encrypted attachments. Each file is sealed in the browser with its own key
// (NHC.fileSeal) and uploaded as ciphertext; the note text holds
// nh-file:ID#KEY, so only readers of the note can open it. Files expire
// after 24 hours. Also: pasted images become WebP, and [m:ss] timestamps in
// the text seek the nearest audio or video above them.
(function () {
  'use strict';
  var h = NH.h;
  var REF = /(!?)\[([^\]\n]*)\]\(nh-file:([A-Za-z0-9]{20})#([A-Za-z0-9_-]{43})\)/g;
  var TS = /\[(?:(\d{1,2}):)?(\d{1,2}):(\d{2})\]/g, HAS_TS = /\[(?:\d{1,2}:)?\d{1,2}:\d{2}\]/;

  // id → Promise<{url, name, type, expires}>; decrypted once per page.
  var cache = {};
  // id → media element, reused across re-renders so playback survives typing.
  var media = {};

  function load(id, key) {
    if (!cache[id]) {
      cache[id] = fetch('/api/files/' + id, { credentials: 'same-origin' }).then(function (r) {
        if (!r.ok) throw new Error(NH.t('file.gone'));
        var exp = +r.headers.get('X-Expires') || 0;
        return r.arrayBuffer().then(function (buf) { return NHC.fileOpen(key, buf); }).then(function (f) {
          return { url: URL.createObjectURL(new Blob([f.bytes], { type: f.type })), name: f.name, type: f.type, expires: exp, size: f.bytes.length };
        });
      });
      cache[id].catch(function () { delete cache[id]; });
    }
    return cache[id];
  }

  function size(n) {
    return n < 1024 ? n + ' B' : n < 1048576 ? (n / 1024).toFixed(0) + ' KB' : (n / 1048576).toFixed(1) + ' MB';
  }

  // Markdown → placeholder spans, done before marked/DOMPurify (which drop
  // unknown URL schemes).
  function preprocess(line) {
    return line.replace(REF, function (_, bang, alt, id, key) {
      return '<span class="nhfile" data-id="' + id + '" data-key="' + key + '" data-alt="' + alt.replace(/[&<>"]/g, function (c) {
        return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c];
      }) + '"></span>';
    });
  }

  function draw(span) {
    var id = span.dataset.id, key = span.dataset.key, alt = span.dataset.alt;
    if (media[id]) { span.replaceWith(media[id]); return; }
    span.classList.add('loading');
    span.textContent = NH.t('file.loading', { name: alt || '…' });
    load(id, key).then(function (f) {
      var main = null, kind = f.type.split('/')[0];
      if (kind === 'image') main = h('img', { src: f.url, alt: alt || f.name, loading: 'lazy' });
      else if (kind === 'audio') main = h('audio', { src: f.url, controls: true, preload: 'metadata' });
      else if (kind === 'video') main = h('video', { src: f.url, controls: true, preload: 'metadata', playsinline: true });
      var dl = h('a', { href: f.url, download: f.name }, NH.icon('download'), f.name);
      var box = h('span.attach' + (main ? '.attach-' + kind : ''), main,
        h('span.attach-meta', dl, h('span.faint', size(f.size) + (f.expires ? ' · ' + NH.t('file.expires', { time: f.expires }) : ''))));
      if (main && kind !== 'image') media[id] = box;
      if (span.isConnected) span.replaceWith(box);
    }, function () {
      span.classList.remove('loading');
      span.classList.add('gone');
      span.replaceChildren(NH.icon('clock'), h('span', NH.t('file.gone_named', { name: alt || id })));
    });
  }

  function secs(m) { return (+(m[1] || 0)) * 3600 + (+m[2]) * 60 + (+m[3]); }

  // [1:23] / [1:02:03] → button that seeks the media above it (or the first one).
  function timestamps(root) {
    var walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
      acceptNode: function (n) {
        return n.parentNode.closest('pre, code, a, button, .locked, .burnblk') || !HAS_TS.test(n.nodeValue) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT;
      }
    });
    var nodes = [];
    for (var n = walk.nextNode(); n; n = walk.nextNode()) nodes.push(n);
    nodes.forEach(function (node) {
      var text = node.nodeValue, out = [], last = 0, m;
      TS.lastIndex = 0;
      while ((m = TS.exec(text))) {
        if (m.index > last) out.push(document.createTextNode(text.slice(last, m.index)));
        var b = h('button.ts', { type: 'button', 'data-t': secs(m) }, NH.icon('play'), m[0].slice(1, -1));
        out.push(b);
        last = TS.lastIndex;
      }
      if (last < text.length) out.push(document.createTextNode(text.slice(last)));
      node.replaceWith.apply(node, out);
    });
  }

  function seek(btn) {
    var root = btn.closest('.md') || document.body;
    var all = NH.$$('audio, video', root), target = null;
    all.forEach(function (m) { if (m.compareDocumentPosition(btn) & Node.DOCUMENT_POSITION_FOLLOWING) target = m; });
    target = target || all[0];
    if (!target) return NH.toast(NH.t('file.no_media'));
    target.currentTime = +btn.dataset.t;
    target.play().catch(function () {});
  }
  document.addEventListener('click', function (e) {
    var b = e.target.closest('button.ts');
    if (b) { e.preventDefault(); seek(b); }
  });

  // Media last played on the page: the source for the "timestamp" command.
  var lastMedia = null;
  document.addEventListener('play', function (e) { lastMedia = e.target; }, true);
  function stamp() {
    var m = lastMedia && lastMedia.isConnected ? lastMedia : NH.$('audio, video');
    if (!m) return '';
    var t = Math.floor(m.currentTime), hh = Math.floor(t / 3600), mm = Math.floor(t / 60) % 60, ss = t % 60;
    return '[' + (hh ? hh + ':' + String(mm).padStart(2, '0') : mm) + ':' + String(ss).padStart(2, '0') + ']';
  }

  function render(root) {
    NH.$$('span.nhfile', root).forEach(draw);
    timestamps(root);
  }

  // ---------- photos: no hidden data ----------
  // A phone writes the place, the time and more into a photo. bare() takes that out of the bytes and leaves the picture
  // as it is, however the photo was added. What is a photo shows in its first bytes; names and types are often missing.
  function ascii(b, at, n) { return String.fromCharCode.apply(null, b.subarray(at, at + n)); }
  function join(parts) {
    var n = parts.reduce(function (s, p) { return s + p.length; }, 0), out = new Uint8Array(n), at = 0;
    parts.forEach(function (p) { out.set(p, at); at += p.length; });
    return out;
  }
  // Exif is a small TIFF file. Calls each(tag, position) for the entries of the list at `at`; false when it is none.
  function tiffList(v, base, at, le, each) {
    if (base + at + 2 > v.byteLength) return false;
    var n = v.getUint16(base + at, le), p = base + at + 2;
    if (!n || n > 200 || p + n * 12 > v.byteLength) return false;
    for (var i = 0; i < n; i++) { var type = v.getUint16(p + i * 12 + 2, le); if (!type || type > 13) return false; }
    for (i = 0; i < n; i++) each(v.getUint16(p + i * 12, le), p + i * 12);
    return true;
  }
  function tiffAt(b, i) {
    return b[i] === 73 && b[i + 1] === 73 && b[i + 2] === 42 && !b[i + 3] || b[i] === 77 && b[i + 1] === 77 && !b[i + 2] && b[i + 3] === 42;
  }
  function turned(b, i) { // how far the picture is turned (1 to 8)
    var v = new DataView(b.buffer, b.byteOffset, b.byteLength), o = 1, le = b[i] === 73;
    if (tiffAt(b, i) && i + 8 <= b.length) tiffList(v, i, v.getUint32(i + 4, le), le, function (tag, p) { if (tag === 0x112) o = v.getUint16(p + 8, le); });
    return o > 1 && o < 9 ? o : 1;
  }
  // Exif with nothing in it but that. Without it, a photo taken upright would lie on its side.
  function turnOnly(o) { return new Uint8Array([77, 77, 0, 42, 0, 0, 0, 8, 0, 1, 1, 18, 0, 3, 0, 0, 0, 1, 0, o, 0, 0, 0, 0, 0, 0]); }

  function bareJPEG(b) {
    var parts = [b.subarray(0, 2)], at = 2, o = 1, slot = 1;
    while (at + 4 <= b.length) {
      if (b[at] !== 255) return null;
      var m = b[at + 1], start = at;
      if (m === 255) { at++; continue; }
      if (m === 0xD9) break;
      at += 2 + (b[at + 2] << 8 | b[at + 3]);
      if (at > b.length) return null;
      if (m === 0xE1 && ascii(b, start + 4, 4) === 'Exif') { o = turned(b, start + 10); continue; }
      // Kept: the JFIF and Adobe headers and the colour profile. The other application blocks and comments go.
      if (m === 0xE0 && ascii(b, start + 4, 4) === 'JFIF') slot = 2;
      else if (m === 0xFE || m > 0xDF && m < 0xF0 && m !== 0xEE && !(m === 0xE2 && ascii(b, start + 4, 11) === 'ICC_PROFILE')) continue;
      if (m === 0xDA) // the picture itself runs up to the next marker
        while (at + 1 < b.length && !(b[at] === 255 && b[at + 1] && b[at + 1] !== 255 && (b[at + 1] < 0xD0 || b[at + 1] > 0xD7))) at++;
      parts.push(b.subarray(start, at));
    }
    if (o > 1) parts.splice(slot, 0, new Uint8Array([255, 0xE1, 0, 34, 69, 120, 105, 102, 0, 0]), turnOnly(o));
    parts.push(new Uint8Array([255, 0xD9])); // what some phones put after the end (a second picture, a short film) goes too
    return join(parts);
  }
  function barePNG(b) {
    var parts = [b.subarray(0, 8)], at = 8, v = new DataView(b.buffer, b.byteOffset, b.byteLength);
    while (at + 12 <= b.length) {
      var end = at + 12 + v.getUint32(at), t = ascii(b, at + 4, 4);
      if (end > b.length) return null;
      if (!/^(eXIf|tEXt|zTXt|iTXt|tIME)$/.test(t)) parts.push(b.subarray(at, end));
      if (t === 'IEND') return join(parts);
      at = end;
    }
    return null;
  }
  function bareWebP(b) {
    var parts = [b.slice(0, 12)], at = 12, v = new DataView(b.buffer, b.byteOffset, b.byteLength), head = null, o = 1;
    while (at + 8 <= b.length) {
      var n = v.getUint32(at + 4, true), end = Math.min(at + 8 + n + n % 2, b.length), t = ascii(b, at, 4);
      if (at + 8 + n > b.length) return null;
      if (t === 'EXIF') o = turned(b, at + (ascii(b, at + 8, 4) === 'Exif' ? 14 : 8));
      else if (t !== 'XMP ') {
        var chunk = b.slice(at, end);
        if (t === 'VP8X') head = chunk;
        parts.push(chunk);
      }
      at = end;
    }
    if (head) head[8] &= ~12;
    if (head && o > 1) { head[8] |= 8; parts.push(new Uint8Array([69, 88, 73, 70, 26, 0, 0, 0]), turnOnly(o)); }
    var out = join(parts);
    new DataView(out.buffer).setUint32(4, out.length - 8, true);
    return out;
  }
  // HEIC, AVIF, TIFF and raw photos: the block with the place is filled with zeros where it stands.
  function blankPlace(b) {
    b = b.slice();
    var v = new DataView(b.buffer);
    for (var i = 0; i + 8 < b.length; i++) if (tiffAt(b, i)) {
      var le = b[i] === 73, places = [];
      tiffList(v, i, v.getUint32(i + 4, le), le, function (tag, p) { if (tag === 0x8825) places.push(p); });
      places.forEach(function (p) {
        var at = v.getUint32(p + 8, le), wipe = [];
        tiffList(v, i, at, le, function (tag, q) {
          var size = v.getUint32(q + 4, le) * [0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8, 4][v.getUint16(q + 2, le)];
          if (size > 4) wipe.push([i + v.getUint32(q + 8, le), size]);
          wipe.push([q, 12]);
        });
        if (wipe.length) { wipe.push([i + at, 2]); b.fill(0, p, p + 12); }
        wipe.forEach(function (w) { b.fill(0, w[0], w[0] + w[1]); });
      });
    }
    return b;
  }
  function bare(b) {
    var clean = null;
    try {
      if (b[0] === 255 && b[1] === 0xD8) clean = bareJPEG(b) || blankPlace(b);
      else if (b[0] === 0x89 && ascii(b, 1, 3) === 'PNG') clean = barePNG(b) || blankPlace(b);
      else if (ascii(b, 0, 4) === 'RIFF' && ascii(b, 8, 4) === 'WEBP') clean = bareWebP(b) || blankPlace(b);
      else if (tiffAt(b, 0) || ascii(b, 4, 4) === 'ftyp' && /^(hei|hev|mif|msf|avi)/.test(ascii(b, 8, 4))) clean = blankPlace(b);
    } catch (e) { clean = null; }
    return clean || b;
  }

  // Images are re-encoded as WebP (max 2560px) when that makes them smaller:
  // screenshots shrink a lot.
  function webp(file) {
    if (!/^image\/(png|jpeg|bmp)$/.test(file.type) || !window.createImageBitmap) return Promise.resolve(file);
    return createImageBitmap(file).then(function (img) {
      var scale = Math.min(1, 2560 / Math.max(img.width, img.height));
      var c = document.createElement('canvas');
      c.width = Math.round(img.width * scale); c.height = Math.round(img.height * scale);
      c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
      return new Promise(function (res) { c.toBlob(res, 'image/webp', 0.85); });
    }).then(function (b) {
      if (!b || b.type !== 'image/webp' || b.size >= file.size) return file;
      return new File([b], (file.name || 'image').replace(/\.\w+$/, '') + '.webp', { type: 'image/webp' });
    }, function () { return file; });
  }

  // upload(file) → markdown that embeds it.
  function upload(file, pasted, target) {
    var name = file.name || (pasted ? 'pasted' : 'file');
    if (pasted && /^image\//.test(file.type) && !file.name) name = 'image-' + new Date().toISOString().slice(0, 19).replace(/[-:T]/g, '');
    return (pasted ? webp(new File([file], name, { type: file.type })) : Promise.resolve(file)).then(function (f) {
      return f.arrayBuffer().then(function (buf) {
        var bytes = bare(new Uint8Array(buf));
        f = new File([bytes], f.name || name, { type: f.type });
        return NHC.fileSeal(bytes, f.name, f.type || 'application/octet-stream');
      })
        .then(function (sealed) {
          return NH.api('POST', target.url, sealed.data, target.headers).then(function (r) {
            var inline = /^(image|audio|video)\//.test(f.type);
            cache[r.id] = Promise.resolve({ url: URL.createObjectURL(f), name: f.name || name, type: f.type, expires: r.expires, size: f.size });
            return (inline ? '!' : '') + '[' + (f.name || name).replace(/[\[\]\n]/g, '') + '](nh-file:' + r.id + '#' + sealed.key + ')';
          });
        });
    });
  }

  window.NHFiles = { preprocess: preprocess, render: render, upload: upload, stamp: stamp, bare: bare };
})();

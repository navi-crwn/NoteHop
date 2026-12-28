// Putting two versions of a text together that were written apart (a tab that lost its connection and the others who
// went on writing). Nothing anybody wrote is lost: changes in different places are both taken, and where two people
// wrote at the same spot both texts stay, one after the other.
//   NHMerge.merge(base, mine, theirs)  base: the last text both sides had; null when nobody knows
//   NHMerge.changes(a, b)              [{i, del, ins}]: how a becomes b, as small steps from the start to the end
//   NHMerge.caret(a, b, pos)           where a caret at pos in a belongs in b
(function (root) {
  'use strict';
  function lines(s) { return s.match(/[^\n]*\n|[^\n]+$/g) || []; }
  function words(s) { return s.match(/\s+|[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]|[\p{L}\p{N}\p{M}_]+|[^]/gu) || []; }

  // The changes from list a to list b (Myers), as [a from, a to, b from, b to]. Texts with very little in common are
  // one big change: that is quicker and still loses nothing.
  function diff(a, b) {
    var s = 0, ea = a.length, eb = b.length, MAX = 800;
    while (s < ea && s < eb && a[s] === b[s]) s++;
    while (ea > s && eb > s && a[ea - 1] === b[eb - 1]) { ea--; eb--; }
    if (s === ea && s === eb) return [];
    var whole = [[s, ea, s, eb]], n = ea - s, m = eb - s;
    if (!n || !m) return whole;
    var v = { 1: 0 }, trace = [], d, k, x, y, found = false;
    for (d = 0; d <= Math.min(n + m, MAX) && !found; d++) {
      trace.push(Object.assign({}, v));
      for (k = -d; k <= d; k += 2) {
        x = k === -d || (k !== d && v[k - 1] < v[k + 1]) ? v[k + 1] : v[k - 1] + 1;
        y = x - k;
        while (x < n && y < m && a[s + x] === b[s + y]) { x++; y++; }
        v[k] = x;
        if (x >= n && y >= m) { found = true; break; }
      }
    }
    if (!found) return whole;
    var out = [];
    x = n; y = m;
    for (d = trace.length - 1; d >= 0; d--) {
      v = trace[d]; k = x - y;
      var pk = k === -d || (k !== d && v[k - 1] < v[k + 1]) ? k + 1 : k - 1, px = v[pk], py = px - pk;
      while (x > px && y > py && x > 0 && y > 0) { x--; y--; }
      if (d === 0) break;
      var last = out[0];
      if (last && last[0] === s + x && last[2] === s + y) { last[0] = s + px; last[2] = s + py; }
      else out.unshift([s + px, s + x, s + py, s + y]);
      x = px; y = py;
    }
    return out;
  }

  function weave(base, a, b, split, resolve) {
    base = split(base); a = split(a); b = split(b);
    var ha = diff(base, a), hb = diff(base, b), out = [], pos = 0, i = 0, j = 0, da = 0, db = 0;
    while (i < ha.length || j < hb.length) {
      var x = ha[i], y = hb[j], from = Math.min(x ? x[0] : Infinity, y ? y[0] : Infinity), to = from, i0 = i, j0 = j, oa = da, ob = db, more = true;
      while (more) { // changes that touch the same part of the base belong together
        more = false;
        if ((x = ha[i]) && (x[0] < to || x[0] === from)) { to = Math.max(to, x[1]); da = x[3] - x[1]; i++; more = true; }
        if ((y = hb[j]) && (y[0] < to || y[0] === from)) { to = Math.max(to, y[1]); db = y[3] - y[1]; j++; more = true; }
      }
      out.push(base.slice(pos, from).join(''));
      var A = a.slice(from + oa, to + da).join(''), B = b.slice(from + ob, to + db).join('');
      out.push(i === i0 ? B : j === j0 ? A : resolve(base.slice(from, to).join(''), A, B));
      pos = to;
    }
    return out.join('') + base.slice(pos).join('');
  }

  function same(o, a, b) { return a === b || b === o ? a : a === o ? b : null; }
  function byLine(o, a, b) {
    var r = same(o, a, b);
    return r !== null ? r : weave(o, a, b, words, byWord);
  }
  // Both texts, with what they share only once.
  function union(a, b) { // a, b: lists
    var pos = 0, out = [];
    diff(a, b).forEach(function (h) { out = out.concat(a.slice(pos, h[0]), b.slice(h[2], h[3]), a.slice(h[0], h[1])); pos = h[1]; });
    return out.concat(a.slice(pos)).join('');
  }
  function real(list) { return list.filter(function (w) { return /\S/.test(w); }).length; }
  function spaced(s) { // words, each with the space before it
    var out = [], space = '';
    words(s).forEach(function (w) { if (/^\s/.test(w)) space += w; else { out.push(space + w); space = ''; } });
    return space ? out.concat(space) : out;
  }
  // The same words changed by both: a text beats a deletion, a longer one its own beginning, and else both stay. When
  // most of the shorter one is in the other too, one of them had already taken in a part of the other.
  function byWord(o, a, b) {
    var r = same(o, a, b);
    if (r !== null) return r;
    if (a.indexOf(b) !== -1) return a;
    if (b.indexOf(a) !== -1) return b;
    var sa = spaced(a), sb = spaced(b), left = 0;
    diff(sa, sb).forEach(function (h) { left += real(sa.slice(h[0], h[1])); });
    if ((real(sa) - left) * 2 >= Math.max(1, Math.min(real(sa), real(sb)))) return union(sa, sb);
    var wa = words(a), wb = words(b), p = 0, q = 0;
    while (p < wa.length && p < wb.length && wa[p] === wb[p]) p++;
    while (p && /^\s+$/.test(wa[p - 1])) p--;
    while (q < wa.length - p && q < wb.length - p && wa[wa.length - 1 - q] === wb[wb.length - 1 - q]) q++;
    while (q && /^\s+$/.test(wa[wa.length - q])) q--;
    return wa.slice(0, p).join('') + wb.slice(p, wb.length - q).join('') + wa.slice(p).join('');
  }

  function common(a, b) { // what both have, for when nobody knows the text they started from
    a = lines(a); b = lines(b);
    var pos = 0, out = [];
    diff(a, b).forEach(function (h) { out.push(a.slice(pos, h[0]).join('')); pos = h[1]; });
    return out.join('') + a.slice(pos).join('');
  }
  function merge(base, mine, theirs) {
    if (mine === theirs) return mine;
    if (base === null || base === undefined) base = common(mine, theirs);
    var r = same(base, mine, theirs);
    return r !== null ? r : weave(base, mine, theirs, lines, byLine);
  }

  function changes(a, b) {
    var s = 0, ea = a.length, eb = b.length;
    while (s < ea && s < eb && a.charCodeAt(s) === b.charCodeAt(s)) s++;
    while (ea > s && eb > s && a.charCodeAt(ea - 1) === b.charCodeAt(eb - 1)) { ea--; eb--; }
    if (s === ea && s === eb) return [];
    var A = a.slice(s, ea), B = b.slice(s, eb);
    if (A.length < 80 || B.length < 80) return [{ i: s, del: A.length, ins: B }];
    var la = lines(A), lb = lines(B), at = [s];
    la.forEach(function (l) { at.push(at[at.length - 1] + l.length); });
    return diff(la, lb).map(function (h) { return { i: at[h[0]], del: at[h[1]] - at[h[0]], ins: lb.slice(h[2], h[3]).join('') }; });
  }
  function caret(a, b, pos) {
    var by = 0;
    changes(a, b).forEach(function (c) {
      if (c.i + c.del <= pos && (c.i < pos || c.del)) by += c.ins.length - c.del;
      else if (c.i < pos) by += Math.min(0, c.i + c.ins.length - pos);
    });
    return Math.max(0, Math.min(b.length, pos + by));
  }

  root.NHMerge = { merge: merge, changes: changes, caret: caret };
})(typeof window === 'undefined' ? module.exports : window);

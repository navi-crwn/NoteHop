// Task lines ("- [ ] …") in a note's text. Checkboxes are numbered in document order outside fenced code; the
// server's ApplyChecks (internal/client/opened.go) uses the same rule. Used by md.js and, for exports, My notes.
(function () {
  'use strict';
  var TASK = /^(\s*(?:[-*+]|\d+[.)])\s+)\[([ xX])\]/;
  var FENCE = /^\s*(```|~~~)/;

  // Walks lines outside fenced code, calling fn(line, index) for task lines.
  function each(src, fn) {
    var lines = src.split('\n'), fence = null, n = 0;
    for (var i = 0; i < lines.length; i++) {
      var f = lines[i].match(FENCE);
      if (f) {
        if (!fence) fence = f[1]; else if (f[1] === fence) fence = null;
        continue;
      }
      if (fence) continue;
      var m = lines[i].match(TASK);
      if (m) { var r = fn(lines[i], n, m); if (r != null) lines[i] = r; n++; }
    }
    return lines.join('\n');
  }

  function set(line, m, checked) {
    return m[1] + '[' + (checked ? 'x' : ' ') + ']' + line.slice(m[0].length);
  }

  function apply(src, checks) {
    if (!checks || !Object.keys(checks).length) return src;
    return each(src, function (line, i, m) {
      return Object.prototype.hasOwnProperty.call(checks, i) ? set(line, m, checks[i]) : null;
    });
  }

  window.NHTasks = { each: each, set: set, apply: apply };
})();

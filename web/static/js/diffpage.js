// The diff page: compare two texts in the browser, and share the result as
// an encrypted read-only note.
(function () {
  'use strict';
  var $ = NH.$, a = $('#diff-a'), b = $('#diff-b'), timer = null, ops = [];
  function run() {
    ops = NHDiff.lines(a.value, b.value);
    var st = NHDiff.stats(ops);
    $('#diff-stats').textContent = NH.t('diff.stats', { added: st.added, removed: st.removed });
    NHDiff.render($('#diff-out'), ops, { context: 3 });
  }
  [a, b].forEach(function (t) { t.addEventListener('input', function () { clearTimeout(timer); timer = setTimeout(run, 150); }); });
  $('#diff-swap').addEventListener('click', function () { var x = a.value; a.value = b.value; b.value = x; run(); });
  $('#diff-share').addEventListener('click', function () {
    if (!a.value && !b.value) return;
    var k = NHC.newKey(), admin = NHC.newKey(), title = NH.t('diffpage.title'), vault = NHC.vault();
    var body = '```diff\n' + NHDiff.text(ops) + '\n```\n';
    NHC.noteKeys(k, '', '').then(function (keys) {
      return Promise.all([NHC.codec(true, keys.aes).encode({ t: title, b: body }), vault ? vault.seal({ t: title, k: k, a: admin, p: '' }) : '']).then(function (r) {
        return NH.api('POST', '/api/notes', { encrypted: true, password: false, salt: '', content: r[0], mode: 'read', slug: '',
          expires_in: 0, max_views: 0, admin: admin, write: keys.write, owner_blob: r[1] });
      });
    }).then(function (res) {
      if (!vault || !res.owned) NH.recent.add({ token: res.token, k: k, a: admin, t: title, created: Math.floor(Date.now() / 1000), expires: 0 });
      NH.copy(NH.noteURL(res.token, { k: k }), NH.t('diffpage.shared'));
      NH.toast(NH.t('copy.key_hint'));
    }, function (x) { NH.toast(x.message, 'err'); });
  });
  run();
})();

// web/static/js/merge.js under Node: putting two texts together never loses what somebody wrote.
//   node scripts/check-merge.js
const M = require('../web/static/js/merge.js').NHMerge;
let bad = 0;
const eq = (name, got, want) => { if (got !== want) { bad++; console.log('FAIL', name, JSON.stringify(got), 'want', JSON.stringify(want)); } };
eq('different lines', M.merge('a\nb\nc', 'A1 a\nb\nc', 'a\nb\nc B1'), 'A1 a\nb\nc B1');
eq('the same spot: both stay', M.merge('one line', 'one line A1', 'one line B1'), 'one line B1 A1');
eq('the other side has only the beginning', M.merge('x', 'x abc def', 'x abc'), 'x abc def');
eq('half a word', M.merge('hello', 'hello wor', 'hello world'), 'hello world');
eq('a deleted line stays deleted', M.merge('a\nb\nc', 'a\nc', 'a\nb\nc!'), 'a\nc!');
eq('a changed line beats a deletion', M.merge('a\nb\nc', 'a\nb2\nc', 'a\nc'), 'a\nb2\nc');
eq('both add a last line', M.merge('g', 'g\nM', 'g\nT'), 'g\nT\nM');
eq('no common text known', M.merge(null, 'a\nM\nb', 'a\nT\nb'), 'a\nT\nM\nb');
eq('two words of one line', M.merge('the quick fox jumps', 'the slow fox jumps', 'the quick fox sleeps'), 'the slow fox sleeps');
eq('text without spaces', M.merge('你好世界', '你好新世界', '你好世界！'), '你好新世界！');
eq('emoji stay whole', M.merge('a', 'a 😀', 'a 😁'), 'a 😁 😀');
eq('one side has a part of the other already', M.merge('x', 'x Q1 Q2', 'x R1 R2 Q1 Q2'), 'x R1 R2 Q1 Q2');
eq('and wrote on', M.merge('x', 'x Q1 Q2 Q3', 'x Q1 R1 Q2'), 'x Q1 R1 Q2 Q3');
eq('caret', M.caret('abc def', 'X abc def', 4), 6);

// Many made-up edits by two people: every word added is there once, and the steps lead from one text to the other.
let r = 7, id = 0;
const rnd = n => (r = (r * 1103515245 + 12345) & 0x7fffffff) % n;
const apply = (a, steps) => steps.slice().reverse().reduce((s, c) => s.slice(0, c.i) + c.ins + s.slice(c.i + c.del), a);
const edit = (s, who) => {
  const added = [];
  for (let k = 0; k < 1 + rnd(3); k++) {
    const i = rnd(s.length + 1);
    if (rnd(4)) { const x = `<${who}${id++}>`; added.push(x); s = s.slice(0, i) + x + s.slice(i); }
  }
  return [s, added.filter(x => s.includes(x))];
};
for (let t = 0; t < 4000; t++) {
  const base = Array.from({ length: rnd(12) }, () => 'w' + rnd(5) + (rnd(3) ? ' ' : '\n')).join('');
  const [a, xa] = edit(base, 'A'), [b, xb] = edit(base, 'B'), m = M.merge(rnd(5) ? base : null, a, b);
  for (const x of xa.concat(xb)) eq(`run ${t}: ${x} once`, m.split(x).length - 1, 1);
  eq(`run ${t}: steps`, apply(a, M.changes(a, b)), b);
  eq(`run ${t}: only one side changed`, M.merge(base, a, base) + M.merge(base, base, b), a + b);
}
console.log(bad ? bad + ' failed' : 'ok');
process.exit(bad ? 1 : 0);

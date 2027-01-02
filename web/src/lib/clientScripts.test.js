import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { emptyRule, errorLine, examples, freeName, highlight, insertAt, nameProblem, ruleOf, scopeText, scriptState, variables } from './clientScripts.js';

const go = new URL('../../../internal/web/clientscripts.go', import.meta.url);

test('the editor explains every variable a script gets', { skip: !existsSync(go) }, () => {
  const set = new Set([...readFileSync(go, 'utf8').matchAll(/"(TD_[A-Z_]+)"/g)].map((m) => m[1]));
  assert.ok(set.size > 15);
  assert.deepEqual(variables.map((v) => v[0]).sort(), [...set].sort());
});

test('examples use variables that exist, have usable names and are valid shell', () => {
  const known = new Set(variables.map((v) => v[0]));
  for (const e of examples) {
    assert.equal(nameProblem(e.name), '', e.id);
    for (const [, v] of e.code.matchAll(/\$\{?(TD_[A-Z_]+)/g)) assert.ok(known.has(v), `${e.id}: ${v}`);
    const r = spawnSync('bash', ['-n', '-s'], { input: e.code });
    if (!r.error) assert.equal(r.status, 0, `${e.id}: ${r.stderr}`);
  }
});

test('highlighting keeps the code as it is', () => {
  const tricky = 'a="x $TD_CLIENT \\" y" # no "string"\necho \'$not\' ${X:-1} "open\n# end';
  for (const code of [tricky, '', '\n', '"', ...examples.map((e) => e.code)]) assert.equal(highlight(code).map((t) => t.text).join(''), code);
  const kinds = highlight(tricky).map((t) => [t.kind, t.text]);
  assert.ok(kinds.some(([k, t]) => k === 'var' && t === '$TD_CLIENT'));
  assert.ok(kinds.some(([k, t]) => k === 'comment' && t === '# no "string"'));
  assert.ok(kinds.some(([k, t]) => k === 'string' && t === "'$not'"));
  assert.deepEqual(highlight('if x$#; then').filter((t) => t.kind).map((t) => t.text), ['if', '$#', 'then']);
  assert.ok(!highlight('/bin/echo my-if').some((t) => t.kind));
});

test('names, errors and inserting', () => {
  assert.equal(nameProblem('lights.sh'), '');
  for (const bad of ['', 'lights', '.sh', 'a b.sh', '../x.sh']) assert.ok(nameProblem(bad), bad);
  assert.ok(nameProblem('a.sh', ['a.sh']));
  assert.equal(freeName('a.sh', ['a.sh', 'a-2.sh']), 'a-3.sh');
  assert.equal(errorLine('line 12: syntax error'), 12);
  assert.equal(errorLine('no such file'), 0);
  assert.deepEqual(insertAt('echo x', 5, 6, '$TD_CLIENT'), { value: 'echo $TD_CLIENT', at: 15 });
});

test('when and for whom, in words', () => {
  const r = emptyRule();
  assert.equal(scopeText(r), 'every client of every server');
  assert.equal(scopeText({ ...r, clients: ['openvpn/anna', 'wg0/bob'] }), 'anna and bob');
  assert.equal(scopeText({ ...r, servers: ['wg0'], clients: ['a/1', 'a/2', 'a/3'] }, () => 'Phones'), 'all clients of Phones, and 3 clients');
  assert.deepEqual(ruleOf({ on: false, online: false, offline: false, servers: [], clients: [] }), r);
  assert.equal(ruleOf({ on: true, online: true, offline: false, servers: [], clients: [] }).offline, false);
});

test('state of a script', () => {
  const s = { rule: { ...emptyRule(), on: true }, runs: [] };
  assert.equal(scriptState(s)[1], 'On');
  assert.equal(scriptState({ ...s, rule: emptyRule() })[1], 'Off');
  assert.equal(scriptState({ ...s, missing: true })[0], 'bad');
  assert.deepEqual(scriptState({ ...s, problem: 'line 3: x' }), ['bad', 'Cannot run', 'line 3: x']);
  // A failed test says nothing about the last real run.
  assert.equal(scriptState({ ...s, runs: [{ event: 'test', ok: false }, { event: 'online', ok: true }] })[1], 'On');
  assert.equal(scriptState({ ...s, runs: [{ event: 'online', ok: false, error: 'exit status 1' }] })[2], 'exit status 1');
  assert.equal(scriptState({ ...s, runs: [{ event: 'online', ok: false, error: 'exit status 6', output: 'a\nno such host' }] })[2], 'exit status 6: no such host');
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fingerprintGroups, keyPicture, keyState, keySummary } from './webKey.js';

const fp = (c) => 'sha256:' + c.repeat(64);
const key = { fingerprint: fp('a'), previous: { fingerprint: fp('b') } };
const node = (o) => ({ connects: true, webKey: '', ...o });

test('what a node checks', () => {
  assert.equal(keyState(key, { own: true }), '');
  assert.equal(keyState(null, node({})), '');
  assert.equal(keyState(key, node({ webKey: fp('a') })), 'current');
  assert.equal(keyState(key, node({ webKey: fp('b') })), 'previous');
  assert.equal(keyState({ fingerprint: fp('a') }, node({ webKey: fp('b') })), 'other');
  assert.equal(keyState(key, node({})), 'off');
  assert.equal(keyState(key, node({ error: 'not connected' })), 'away');
  // This web UI connects to it: only joining can be checked.
  assert.equal(keyState(key, node({ connects: false })), '');
  assert.equal(keyState(key, node({ connects: false, webKey: fp('a') })), 'current');
});

test('the headline says the worst first', () => {
  const s = (...n) => keySummary(key, n.map(node));
  assert.equal(keySummary(key, [{ own: true }, node({ connects: false })]).level, 'idle');
  assert.equal(s({ webKey: fp('a') }).level, 'ok');
  assert.match(s({ webKey: fp('a') }, { error: 'x' }).text, /The connected node checks .* 1 node not connected now\.$/);
  assert.match(s({ webKey: fp('a') }, { webKey: fp('a') }).text, /^Both/);
  assert.match(s({ webKey: fp('a') }, { webKey: fp('a') }, { webKey: fp('a') }).text, /^All 3/);
  assert.equal(s({ webKey: fp('a') }, { webKey: fp('b') }, {}).title, '1 node does not check this web UI');
  assert.equal(s({ webKey: fp('b') }, { webKey: fp('b') }).title, '2 nodes still have the old key');
  assert.equal(s({ error: 'x' }).level, 'idle');
});

test('the fingerprint to read and to look at', () => {
  assert.equal(fingerprintGroups(fp('a')).length, 16);
  assert.deepEqual(fingerprintGroups(''), []);
  const a = keyPicture('sha256:' + 'ff00'.repeat(16));
  assert.ok(a.cells.length && a.cells.every(([x, y]) => x >= 0 && x < 7 && y >= 0 && y < 7));
  for (const [x, y] of a.cells) assert.ok(a.cells.some(([u, v]) => u === 6 - x && v === y), 'the same left and right');
  assert.notDeepEqual(a, keyPicture('sha256:' + '00ff'.repeat(16)));
  assert.deepEqual(keyPicture('').cells, []);
});

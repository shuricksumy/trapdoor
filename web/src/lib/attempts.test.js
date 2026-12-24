// node --test: words for connection attempts.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { KINDS, kind, split, times, looping, loopHint } from './attempts.js';

test('every kind the agent reports has words', () => {
  for (const k of ['login', 'revoked', 'expired', 'cert', 'key', 'timeout', 'junk', 'cipher', 'tls', 'duplicate', 'source', 'rejected']) assert.ok(KINDS[k].label && KINDS[k].hint, k);
  assert.equal(kind({ kind: 'new-kind' }).label, 'new-kind');
  assert.equal(kind({ kind: 'cert', detail: 'CRL has expired' }).label, 'Revocation list expired');
  assert.match(kind({ kind: 'cipher', detail: 'AES-128-CBC' }).hint, /server\.conf\. The device offers AES-128-CBC\.$/);
  assert.match(kind({ kind: 'source', detail: '192.168.77.5' }).hint, /Sent from 192\.168\.77\.5\.$/);
  assert.equal(kind({ kind: 'tls' }).hint, KINDS.tls.hint);
});

test('known clients first, unknown devices apart', () => {
  const { known, unknown } = split([{ kind: 'key', ip: '198.51.100.9' }, { kind: 'login', name: 'anna' }]);
  assert.deepEqual([known.length, unknown.length], [1, 1]);
  assert.equal(known[0].name, 'anna');
  assert.deepEqual(split(undefined), { known: [], unknown: [] });
});

test('loops', () => {
  const now = new Date('2026-12-01T12:00:00Z');
  assert.equal(looping({ last: '2026-12-01T11:55:00Z' }, now), true);
  assert.equal(looping({ last: '2026-12-01T05:01:00Z' }, now), false);
  assert.match(loopHint({ ips: ['203.0.113.5', '203.0.113.6'] }), /several addresses/);
  assert.match(loopHint({ ips: ['203.0.113.5'] }), /same network/);
  assert.equal(times(1), 'once');
  assert.equal(times(1592), '1,592 times');
});

test('rejected says which setting', () => {
  assert.match(kind({ kind: 'rejected', detail: 'disable' }).hint, /refused the client\. Its client file \(ccd\) has disable\.$/);
  assert.equal(kind({ kind: 'rejected', detail: '' }).hint, KINDS.rejected.hint);
});

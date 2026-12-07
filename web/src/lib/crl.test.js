// node --test: which CRLs the dashboard flags.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { crlDue, crlAttention } from './crl.js';

const now = new Date('2026-12-07T12:00:00Z');
const at = (days) => new Date(now.getTime() + days * 86400000).toISOString();

test('due: a quarter of the lifetime, at most 14 days', () => {
  assert.equal(crlDue({ this_update: at(-1), next_update: at(3650) }, now), false);
  assert.equal(crlDue({ this_update: at(-3640), next_update: at(10) }, now), true);
  assert.equal(crlDue({ this_update: at(-1), next_update: at(6) }, now), false); // weekly, fetched today
  assert.equal(crlDue({ this_update: at(-6), next_update: at(1) }, now), true); // the download stopped
  assert.equal(crlDue({ this_update: at(-8), next_update: at(-1) }, now), true); // expired
  assert.equal(crlDue({ next_update: at(5) }, now), true); // lifetime unknown: 14 days
  assert.equal(crlDue({ error: 'not a CRL' }, now), false);
});

test('attention: due and unreadable, soonest first', () => {
  const list = crlAttention([
    { path: 'root.pem', this_update: at(-1), next_update: at(180) },
    { path: 'company.pem', this_update: at(-6), next_update: at(1) },
    { path: 'junk.pem', error: 'not a CRL' },
    { path: 'crl.pem', this_update: at(-3640), next_update: at(-2) },
  ], now);
  assert.deepEqual(list.map((c) => c.path), ['junk.pem', 'crl.pem', 'company.pem']);
  assert.deepEqual(crlAttention(undefined, now), []);
});

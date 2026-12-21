// node --test: the client check's form.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { checkQuery, MARKS } from './check.js';

test('address and port', () => {
  assert.deepEqual(checkQuery('', ''), { query: '' });
  assert.deepEqual(checkQuery(' 192.168.111.65 ', ''), { query: '?target=192.168.111.65' });
  assert.deepEqual(checkQuery('192.168.111.65', '80'), { query: '?target=192.168.111.65&port=80' });
  assert.ok(checkQuery('', '80').error);
  assert.ok(checkQuery('wled.local', '').error);
  assert.ok(checkQuery('192.168.1.256', '').error);
  assert.ok(checkQuery('10.0.0.1', '0').error);
  assert.ok(checkQuery('10.0.0.1', '65536').error);
  assert.ok(checkQuery('10.0.0.1', '8o').error);
});

test('every step state has a mark', () => {
  for (const s of ['ok', 'warn', 'bad', 'info']) assert.ok(MARKS[s].mark && MARKS[s].label);
});

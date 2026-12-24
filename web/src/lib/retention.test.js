import { test } from 'node:test';
import assert from 'node:assert/strict';
import { deletes, keepChoices, keepLabel, KEEP } from './retention.js';

test('keepLabel', () => {
  assert.equal(keepLabel(0), 'Forever');
  assert.equal(keepLabel(365), '1 year');
  assert.equal(keepLabel(45), '45 days');
  assert.equal(keepLabel(1), '1 day');
});

test('keepChoices puts an own value in order, Forever first', () => {
  assert.equal(keepChoices(90), KEEP);
  assert.deepEqual(keepChoices(45).map(([d]) => d), [0, 30, 45, 90, 180, 365, 730]);
  assert.deepEqual(keepChoices(1000).map(([d]) => d), [0, 30, 90, 180, 365, 730, 1000]);
});

test('deletes', () => {
  assert.equal(deletes(null), '');
  assert.equal(deletes({ sessions: 0, hours: 0, attempts: 0 }), '');
  assert.equal(deletes({ sessions: 1, hours: 0, attempts: 0 }), '1 session');
  assert.equal(deletes({ sessions: 2, hours: 1200, attempts: 0 }), '2 sessions and 1,200 hours of traffic');
  assert.equal(deletes({ sessions: 2, hours: 1, attempts: 3 }), '2 sessions, 1 hour of traffic and 3 attempt records');
});

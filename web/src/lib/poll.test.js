import { test } from 'node:test';
import assert from 'node:assert/strict';
import { poll } from './poll.js';

globalThis.document = { visibilityState: 'visible' };
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

test('polls again and again, also after an error, until stopped', async () => {
  let n = 0;
  const stop = poll(async () => { n++; throw new Error('no answer'); }, 5);
  await wait(60);
  stop();
  const was = n;
  assert.ok(was > 2);
  await wait(30);
  assert.equal(n, was);
});

test('stopped while a request is running: no more polls', async () => {
  let n = 0;
  let answer;
  const stop = poll(() => { n++; return new Promise((r) => (answer = r)); }, 5);
  stop();
  answer();
  await wait(30);
  assert.equal(n, 1);
});

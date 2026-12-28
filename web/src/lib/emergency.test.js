import { test } from 'node:test';
import assert from 'node:assert/strict';
import { refusedWhy, timeLeft, emergencyText, activeOn, stuck, triedText } from './emergency.js';
import { attention } from './home.js';

const now = new Date('2026-12-25T12:00:00Z');
const at = (min) => new Date(+now + min * 60000).toISOString();

test('time left', () => {
  assert.equal(timeLeft(at(0.5), now), 'less than a minute');
  assert.equal(timeLeft(at(5), now), '5 min');
  assert.equal(timeLeft(at(60), now), '1 h');
  assert.equal(timeLeft(at(125), now), '2 h 5 min');
  assert.equal(timeLeft(at(1440 + 65), now), '1 day 1 h');
  assert.equal(timeLeft(at(3 * 1440), now), '3 days');
});

test('why a device is refused', () => {
  assert.equal(refusedWhy({ kind: 'login', detail: 'missing' }), 'its profile sends no password');
  assert.equal(refusedWhy({ kind: 'login' }), 'wrong or missing password');
  assert.equal(refusedWhy({ kind: 'something new' }), 'refused by the server');
});

test('what the banner says', () => {
  const e = { state: 'waiting', address: '10.8.0.9', from: [] };
  assert.match(emergencyText(e).text, /Waiting for the device to try/);
  assert.match(emergencyText({ ...e, from: ['203.0.113.7'] }).text, /from 203\.0\.113\.7/);
  assert.match(emergencyText({ ...e, refused: 'cert' }).text, /another certificate authority/);
  assert.equal(emergencyText({ ...e, state: 'connected' }).tone, 'ok');
  assert.match(emergencyText({ ...e, state: 'error', error: 'x' }).text, /Not working: x/);
});

test('active: only while its time runs', () => {
  const list = [{ id: 'a' }, { id: 'b', emergency: { client: 'x', until: at(5) } }, { id: 'c', emergency: { client: 'y', until: at(-1) } }];
  assert.deepEqual(activeOn(list, now).map((x) => x.server.id), ['b']);
});

test('Home: a blocked device that tries to connect', () => {
  const r = { name: 'phone', label: 'Phone', kind: 'revoked', revoked: true, count: 3, ip: '203.0.113.5', last: at(-5) };
  assert.match(triedText(r, now), /^3 times, last .+ from 203\.0\.113\.5$/);
  assert.match(triedText({ ...r, count: 1 }, now), /^5 minutes ago from/);
  const s = { id: 'o', name: 'VPN', type: 'openvpn', pki_ready: true, openvpn_version: '2.7', refused: [r] };
  const list = attention([s], { now });
  assert.equal(list.length, 1);
  assert.equal(list[0].tone, 'bad');
  assert.match(list[0].text, /VPN: Phone is blocked and tried to connect 3 times/);
});

test('Home: stuck devices and emergency access need attention', () => {
  const refused = [{ name: 'cabin', label: 'Cabin router', kind: 'login', last: at(-3) }, { name: 'gone', kind: 'revoked', revoked: true, count: 1, ip: '203.0.113.5', last: at(-3) }];
  assert.deepEqual(stuck(refused).map((r) => r.name), ['cabin']);
  const s = { id: 'o', name: 'VPN', type: 'openvpn', pki_ready: true, openvpn_version: '2.7', refused, emergency: { client: 'cabin', label: 'Cabin router', until: at(5), state: 'waiting' } };
  const on = attention([s], { now });
  assert.deepEqual(on.filter((x) => !/gone/.test(x.text)).length, 1); // one line about the client, not two
  assert.match(on.find((x) => !/gone/.test(x.text)).text, /emergency access is on for Cabin router/i);
  const off = attention([{ ...s, emergency: undefined }], { now });
  assert.equal(off.length, 2);
  assert.match(off[1].text, /Cabin router is back but cannot connect/);
  assert.equal(off[1].path, '/client?name=cabin');
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { connectionPill, serverText, findConnections, nameFromEmail, ownerStatus, ownerTotals, sendable, suggestions } from './owners.js';

const now = Date.parse('2026-12-20T12:00:00Z');
const c = (name, more = {}) => ({ server: 'wg0', name, state: 'ok', online: false, ...more });
const status = (kind, clients) => ownerStatus({ kind, clients }, () => 'Home', now);

test('offline is normal for a person and a problem for a place', () => {
  const away = [c('phone', { last_seen: '2026-12-20T09:00:00Z' }), c('laptop', { last_seen: '2026-12-01T09:00:00Z' })];
  assert.deepEqual(status('person', away), { tone: 'off', label: 'Offline', detail: 'Last online 3 hours ago' });
  assert.equal(status('place', away).tone, 'bad');
  assert.equal(status('person', [c('phone')]).detail, 'Never online');
});

test('online: with what, or how many', () => {
  const some = [c('phone', { online: true, label: 'Pixel' }), c('laptop')];
  assert.equal(status('person', some).detail, 'With Pixel, Home');
  assert.deepEqual([status('place', some).tone, status('place', some).label], ['warn', '1 of 2 connected']);
  assert.equal(status('place', some).detail, 'Offline: laptop');
  // One that is turned off is not missed.
  const all = [c('router', { online: true }), c('old', { state: 'off' })];
  assert.deepEqual([status('place', all).tone, status('place', all).label], ['ok', '1 of 1 connected']);
});

test('a place without a working connection, or whose server does not answer', () => {
  assert.equal(status('place', []).label, 'No connections yet');
  assert.equal(status('place', [c('old', { state: 'off' })]).label, 'No working connection');
  assert.equal(status('place', [c('router', { state: 'unknown' })]).label, 'Not known');
});

test('a server and its type, not twice', () => {
  assert.equal(serverText('Home', 'WireGuard'), 'Home · WireGuard');
  assert.equal(serverText('My wireguard', 'WireGuard'), 'My wireguard');
  assert.equal(serverText('wg0', undefined), 'wg0');
});

test('totals', () => {
  assert.deepEqual(ownerTotals([c('a', { online: true, upload: 1, download: 2 }), c('b', { state: 'off', upload: 3, download: 4 })]), { upload: 4, download: 6, online: 1, usable: 1, all: 2 });
});

test('the pill of a connection', () => {
  assert.equal(connectionPill(c('a')).tone, 'off');
  assert.equal(connectionPill(c('a'), 'place').tone, 'bad');
  assert.equal(connectionPill(c('a', { always_on: true })).tone, 'bad');
  assert.equal(connectionPill(c('a', { state: 'missing' })).label, 'Deleted');
  assert.equal(connectionPill(c('a', { state: 'off' }), 'place').label, 'Turned off');
});

test('what can be sent', () => {
  assert.equal(sendable(c('a')), true);
  assert.equal(sendable(c('a', { own_key: true })), false);
  assert.equal(sendable(c('a', { state: 'ended' })), false);
});

test('the search also finds the server and what it is for', () => {
  const list = [c('a'), c('b', { server: 'wg1', email: 'bob@example.com' })];
  const servers = [{ id: 'wg0', name: 'Main', purpose: 'Reach home' }, { id: 'wg1', name: 'Travel' }];
  assert.deepEqual(findConnections(list, 'HOME', servers).map((x) => x.name), ['a']);
  assert.deepEqual(findConnections(list, 'bob', servers).map((x) => x.name), ['b']);
  assert.equal(findConnections(list, ' ', servers).length, 2);
});

test('suggestions: the same email address', () => {
  const free = [c('a', { email: 'Ann@example.com' }), c('b', { email: 'bob@example.com' }), c('d', { email: 'ann@example.com' }), c('e')];
  const got = suggestions(free, [{ id: 7, email: 'bob@example.com' }, { id: 8, email: '' }]);
  assert.deepEqual(got.map((s) => [s.email, s.owner?.id ?? null, s.clients.length]), [['Ann@example.com', null, 2], ['bob@example.com', 7, 1]]);
  assert.equal(nameFromEmail('ann.k@example.com'), 'Ann k');
});

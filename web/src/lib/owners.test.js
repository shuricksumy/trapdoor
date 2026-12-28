import { test } from 'node:test';
import assert from 'node:assert/strict';
import { blockState, byNode, deviceStatus, deviceConnections, lastOnline, nodeUse, shares, clientNameFor, findDevices, findOwners, newClientPage, placePage, placeText, sortOwners, connectionPill, serverText, findConnections, nameFromEmail, ownerStatus, ownerTotals, sendable, suggestions } from './owners.js';

const now = Date.parse('2026-12-20T12:00:00Z');
const c = (name, more = {}) => ({ server: 'wg0', name, state: 'ok', online: false, ...more });
const status = (kind, clients) => ownerStatus({ kind, clients }, () => 'Home', now);

test('offline is grey, for a person and for a place', () => {
  const away = [c('phone', { last_seen: '2026-12-20T09:00:00Z' }), c('laptop', { last_seen: '2026-12-01T09:00:00Z' })];
  assert.deepEqual(status('person', away), { tone: 'off', label: 'Offline', detail: 'Last online 3 hours ago' });
  assert.deepEqual(status('place', away), status('person', away));
  assert.deepEqual(status('person', [c('phone')]), { tone: 'off never', label: 'Never online', detail: '' });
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
  assert.equal(connectionPill(c('a')).label, 'Never online');
  assert.equal(connectionPill(c('a', { always_on: true, last_seen: '2026-12-20T09:00:00Z' })).tone, 'off');
  assert.equal(connectionPill(c('a', { state: 'missing' })).label, 'Deleted');
  assert.equal(connectionPill(c('a', { state: 'off' })).tone, 'bad blocked');
});

test('a device is blocked when all its connections are', () => {
  const st = (...clients) => deviceStatus({ kind: 'person', clients }, () => 'Home', now);
  const off = (n, more) => c(n, { state: 'off', ...more });
  assert.equal(st().label, 'No connections yet');
  assert.equal(st(c('a')).label, 'Never online');
  assert.deepEqual([st(off('a'), off('b')).label, st(off('a')).tone], ['Blocked', 'bad blocked']);
  assert.match(st(off('a')).detail, /Never online/);
  assert.match(st(off('a', { tried: { last: new Date(now - 60000).toISOString() } }), off('b')).detail, /^Tried to connect/);
  // Ended and deleted ones cannot connect anyway.
  assert.equal(st(off('a'), c('b', { state: 'ended' }), c('d', { state: 'missing' })).label, 'Blocked');
  assert.equal(st(c('a', { state: 'ended' })).label, 'Never online');
  const part = st(off('a'), c('b', { online: true }), c('d', { state: 'unknown' }));
  assert.deepEqual(part, { tone: 'warn', label: 'Partly blocked, 1 of 3', detail: 'Not blocked: b (Home, online); d (Home, does not answer)' });
  // Blocked, but its session is still there, e.g. through emergency access.
  assert.equal(st(off('a', { online: true })).label === 'Blocked', false);
  assert.equal(st(off('a', { online: true }), off('b')).label, 'Partly blocked, 1 of 2');
  assert.equal(blockState([off('a'), c('b')]).open.length, 1);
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

const people = [
  { id: 1, kind: 'person', name: 'Ann', email: 'ann@example.com', note: '', clients: [c('ann-phone', { online: true, upload: 5 })] },
  { id: 2, kind: 'place', name: 'Cabin', email: '', note: 'By the lake', clients: [c('router')] },
  { id: 3, kind: 'person', name: 'Bob', email: '', note: '', clients: [c('bob', { upload: 9 })] },
];
const devices = [{ id: 7, name: 'iPhone', comment: 'Blue', owner_id: 1, clients: [c('ann-phone')] }, { id: 8, name: 'Spare', comment: '', owner_id: 0, clients: [] }];

test('the search finds people by their devices and connections', () => {
  const names = (q) => findOwners(people, devices, q).map((o) => o.name);
  assert.deepEqual(names('IPHONE'), ['Ann']);
  assert.deepEqual(names('router'), ['Cabin']);
  assert.deepEqual(names('lake'), ['Cabin']);
  assert.equal(names('').length, 3);
  assert.deepEqual(findDevices(devices, people, 'ann').map((d) => d.name), ['iPhone']);
  assert.deepEqual(findDevices(devices, people, 'spare').map((d) => d.name), ['Spare']);
});

test('sorting', () => {
  const names = (s) => sortOwners(people, s).map((o) => o.name);
  assert.deepEqual(names('name'), ['Ann', 'Bob', 'Cabin']);
  assert.deepEqual(names('attention'), ['Cabin', 'Ann', 'Bob']);
  assert.deepEqual(names('traffic'), ['Bob', 'Ann', 'Cabin']);
  assert.deepEqual(names('online'), ['Ann', 'Bob', 'Cabin']);
});

test('by node: servers and nodes without a connection too', () => {
  const page = {
    nodes: [{ host: '', name: 'main' }, { host: 'vps', name: 'vps', error: 'down' }, { host: 'new', name: 'new' }],
    servers: [{ id: 'openvpn' }, { id: 'wg0' }],
  };
  const got = byNode([c('a'), c('b', { server: 'vps.wg0', state: 'unknown' }), c('d', { server: 'gone.wg0' })], page);
  assert.deepEqual(got.map((g) => [g.node.name, g.servers.map((s) => `${s.server.id}:${s.clients.length}`).join(' '), g.lost.map((x) => x.name).join()]), [
    ['main', 'openvpn:0 wg0:1', 'd'],
    ['vps', '', 'b'],
    ['new', '', ''],
  ]);
});

test('a name for the new client, and where it opens', () => {
  assert.equal(clientNameFor('Anna K.', 'My iPhone 15'), 'anna-k-my-iphone-15');
  assert.equal(clientNameFor('Дача'), '');
  assert.equal(newClientPage({ id: 7, name: 'My iPhone' }, { name: 'Ann' }), '/clients?new=ann-my-iphone&device=7&for=My+iPhone');
});

test('whom a client belongs to', () => {
  assert.equal(placeText({ id: 1, name: 'Ann', device: { id: 7, name: 'iPhone' } }), 'Ann · iPhone');
  assert.equal(placeText({ id: 0, name: '', device: { id: 7, name: 'iPhone' } }), 'iPhone');
  assert.equal(placePage({ id: 1, name: 'Ann' }), '/people?id=1');
  assert.equal(placePage({ id: 1, device: { id: 7 } }), '/people?device=7');
});

test("a device's connections, and where it has none", () => {
  const page = {
    nodes: [{ host: '', name: 'main' }, { host: 'vps', name: 'vps', error: 'timeout' }],
    servers: [{ id: 'openvpn', name: 'OpenVPN', type: 'openvpn' }, { id: 'wg0', name: 'Home', type: 'wireguard', purpose: 'At home' }],
  };
  const clients = [c('a'), c('b'), c('x', { server: 'vps.wg0', state: 'unknown' })];
  const got = deviceConnections(clients, page, { openvpn: 'OpenVPN', wireguard: 'WireGuard' });
  assert.deepEqual(got.rows.map((r) => `${r.c.name}: ${r.text}`), ['a: Home · WireGuard on main: At home', 'b: Home · WireGuard on main: At home', 'x: vps.wg0']);
  assert.deepEqual(got.free.map((f) => f.text), ['OpenVPN on main']);
  assert.equal(deviceConnections([], { ...page, nodes: page.nodes.slice(0, 1) }).free[0].text, 'OpenVPN');
  const use = (list) => byNode(list, page).map((g) => nodeUse(g).label);
  assert.deepEqual(use(clients), ['Offline', 'Does not answer']);
  assert.deepEqual(use([c('a', { online: true }), c('b')])[0], '1 online');
  assert.deepEqual(use([])[0], 'Not used');
});

test('last online, and who used the most', () => {
  assert.equal(lastOnline([c('a', { last_seen: '2026-12-01T12:00:00Z' }), c('b', { last_seen: '2026-12-17T12:00:00Z' })], now), '3 days ago');
  assert.equal(lastOnline([c('a', { online: true })], now), 'Now');
  assert.equal(lastOnline([], now), 'Never');
  const rows = shares([{ key: 1, label: 'small', clients: [c('a', { upload: 10, download: 15 })] }, { key: 2, label: 'none', clients: [c('b')] }, { key: 3, label: 'big', clients: [c('d', { upload: 50 }), c('e', { download: 50 })] }]);
  assert.deepEqual(rows, [{ key: 3, label: 'big', bytes: 100, share: 1 }, { key: 1, label: 'small', bytes: 25, share: 0.25 }]);
  assert.deepEqual(shares([]), []);
});

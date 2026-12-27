import { test } from 'node:test';
import assert from 'node:assert/strict';

import { clientDays, clientPage, clientPills, clientRows, downText, findRows, historyClock, ipOf, listFilters, loginText, networkOf, nextSort, sortedAs } from './client.js';

test('the search finds the person or place', () => {
  const rows = clientRows([{ name: 'phone' }, { name: 'router' }], { owners: { router: { id: 1, kind: 'place', name: 'Cabin', device: { id: 2, name: 'Mikrotik' } } } });
  assert.deepEqual(findRows(rows, { search: 'cabin' }).map((r) => r.name), ['router']);
  assert.deepEqual(findRows(rows, { search: 'mikro' }).map((r) => r.name), ['router']);
});

test('the address of the page', () => {
  assert.equal(clientPage('a@b.c'), '/client?name=a%40b.c');
});

test('the internet address without protocol and port', () => {
  assert.equal(ipOf('203.0.113.7:4711'), '203.0.113.7');
  assert.equal(ipOf('udp4:203.0.113.7:4711'), '203.0.113.7');
  assert.equal(ipOf('tcp4-server:203.0.113.7:4711'), '203.0.113.7');
  assert.equal(ipOf('[2001:db8::1]:51820'), '2001:db8::1');
  assert.equal(ipOf('2001:db8::1'), '2001:db8::1');
  assert.equal(ipOf(undefined), '');
});

test('pills: online or not, then what is wrong', () => {
  const labels = (x) => clientPills(x).map((p) => p.label);
  const later = new Date(Date.now() + 200 * 86400e3).toISOString();
  const soon = new Date(Date.now() + 5 * 86400e3).toISOString();
  assert.deepEqual(labels({ cert: { status: 'valid', not_after: later }, online: true }), ['Online']);
  assert.deepEqual(labels({ cert: { status: 'valid', not_after: soon }, online: true }), ['Online', 'Certificate ends soon']);
  assert.deepEqual(labels({ cert: { status: 'expired', not_after: '2020-01-01' } }), ['Offline', 'Certificate expired']);
  assert.deepEqual(labels({ cert: { status: 'revoked', not_after: later } }), ['Offline', 'Revoked']);
  assert.deepEqual(labels({ peer: { disabled: true, expired: true } }), ['Offline', 'Disabled']);
  assert.deepEqual(labels({ peer: { expired: true } }), ['Offline', 'Ended']);
});

test('days online, counted from the first time it was seen', () => {
  const report = {
    from: '2026-12-01T00:00:00Z', to: '2026-12-05T00:00:00Z', step: 'day', tracked: '2026-11-01T00:00:00Z',
    starts: ['2026-12-01T00:00:00Z', '2026-12-02T00:00:00Z', '2026-12-03T00:00:00Z', '2026-12-04T00:00:00Z'],
    server: [86400, 86400, 86400, 43200],
    clients: [{ name: 'anna', online_seconds: 86400 + 21600, buckets: [0, 0, 86400, 21600] }],
  };
  const now = new Date('2026-12-04T12:00:00Z');
  const { days, pct } = clientDays(report, 'anna', now, '2026-12-03T00:00:00Z');
  assert.equal(pct, 83.3); // 30 of the 36 hours since then
  assert.deepEqual(days[0].parts, [{ kind: 'none', frac: 1 }]); // before that
  assert.deepEqual(clientDays(report, 'anna', now).days[0].parts, [{ kind: 'off', frac: 1 }]);
  assert.deepEqual(days[2].parts, [{ kind: 'on', frac: 1 }]);
  assert.deepEqual(days[3].parts, [{ kind: 'on', frac: 0.5 }, { kind: 'off', frac: 0.5 }]);
  assert.equal(clientDays(report, 'anna', now, '2026-10-01T00:00:00Z').pct, 35.7);
  assert.equal(clientDays(report, 'new', now).pct, null);
});

test('how it logs in', () => {
  assert.equal(loginText({ totp: false, static_password: false }), 'Certificate only');
  assert.equal(loginText({ totp: true, static_password: true }), 'Certificate and authenticator code, password');
});

test('rows of the list: OpenVPN', () => {
  const now = new Date('2026-12-26T12:00:00Z').getTime();
  const cert = (name, status, not_after, more = {}) => ({ name, serial: name, status, not_after, current: true, kind: 'client', ...more });
  const rows = clientRows([
    cert('anna', 'valid', '2028-01-01T00:00:00Z', { notes: "Anna's phone" }),
    cert('bob', 'valid', '2027-01-05T00:00:00Z'),
    cert('cabin', 'expired', '2020-01-01T00:00:00Z'),
    cert('dan', 'revoked', '2027-01-05T00:00:00Z'),
    cert('anna', 'valid', '2027-01-01T00:00:00Z', { current: false }),
    cert('server', 'valid', '2028-01-01T00:00:00Z', { kind: 'server' }),
  ], {
    live: [{ name: 'anna', virtual_address: '10.8.0.6', connected_since: '2026-12-26T10:00:00Z' }],
    uptime: [{ name: 'bob', last_seen: '2026-12-20T00:00:00Z' }], month: [{ name: 'bob', upload: 1, download: 2 }],
    staticIPs: { cabin: '10.8.0.50' }, emails: { bob: 'bob@example.com' }, notify: { anna: true }, refused: [{ name: 'cabin', kind: 'expired' }],
  }, now);
  assert.deepEqual(rows.map((r) => `${r.name} ${r.state}`), ['anna ok', 'bob expiring', 'cabin expired', 'dan off']);
  assert.equal(rows[0].label, "Anna's phone");
  assert.equal(rows[0].address, '10.8.0.6');
  assert.ok(rows[0].online && rows[0].notify && !rows[1].online);
  assert.equal(rows[1].traffic, 3);
  assert.equal(rows[2].address, '10.8.0.50');
  assert.equal(rows[2].refused.kind, 'expired');

  const count = Object.fromEntries(listFilters().map((f) => [f.key, rows.filter(f.which).length]));
  assert.deepEqual(count, { all: 4, online: 1, offline: 2, expiring: 1, expired: 1, off: 1 });
  assert.deepEqual(findRows(rows, { sort: 'seen' }).map((r) => r.name), ['anna', 'bob', 'cabin', 'dan']);
  assert.equal(findRows(rows, { sort: 'traffic' })[0].name, 'bob');
  const order = (sort) => findRows(rows, { sort }).map((r) => r.name);
  assert.deepEqual(order('-name'), ['dan', 'cabin', 'bob', 'anna']);
  assert.deepEqual(order('-seen'), ['bob', 'anna', 'cabin', 'dan']); // never seen: last either way
  assert.deepEqual(order('address'), ['anna', 'cabin', 'bob', 'dan']);
  assert.deepEqual(order('-address'), ['cabin', 'anna', 'bob', 'dan']);
  assert.deepEqual(order('until'), ['cabin', 'bob', 'dan', 'anna']);
  assert.deepEqual(order('nonsense'), order('name'));
  assert.deepEqual(findRows(rows, { search: '10.8.0.50' }).map((r) => r.name), ['cabin']);
  assert.deepEqual(findRows(rows, { search: 'BOB@' }).map((r) => r.name), ['bob']);
});

test('rows of the list: WireGuard, no end date is fine', () => {
  const rows = clientRows([
    { name: 'tablet', address: '10.9.0.2' },
    { name: 'guest', address: '10.9.0.3', expired: true, expires_at: '2020-01-01T00:00:00Z' },
    { name: 'old', address: '10.9.0.4', disabled: true },
  ]);
  assert.deepEqual(rows.map((r) => r.state), ['ok', 'expired', 'off']);
  assert.equal(rows[0].address, '10.9.0.2');
});

test('sorting by a column: a second click turns it round', () => {
  assert.equal(nextSort('name', 'traffic'), 'traffic');
  assert.equal(nextSort('traffic', 'traffic'), '-traffic');
  assert.equal(nextSort('-traffic', 'traffic'), 'traffic');
  assert.equal(sortedAs('traffic', 'traffic'), 'descending');
  assert.equal(sortedAs('-traffic', 'traffic'), 'ascending');
  assert.equal(sortedAs('name', 'name'), 'ascending');
  assert.equal(sortedAs('name', 'traffic'), null);
});

test('history is loaded again every minute, and right after a connect or disconnect', () => {
  const due = historyClock(6, 4);
  const run = (key, n) => Array.from({ length: n }, () => (due(key) ? 'x' : '.')).join('');
  assert.equal(run('', 12), '.....x.....x');
  assert.equal(run('10:00', 11), 'xxxx.....x.');
  assert.equal(run('', 5), 'xxxx.');
});

test('its networks: what it reaches and what is behind it', () => {
  const v = networkOf('anna', {
    net: { full_tunnel: false, routes: ['192.168.7.0/24', '172.16.0.0/16'], lan: ['192.168.50.0/24'], named: [{ name: 'Office', as: 'route' }, { name: 'Home', as: 'lan' }] },
    server: { pushes_full_tunnel: false, client_lans: { bob: ['192.168.7.0/24'], anna: ['172.16.0.0/16'] } },
    named: [{ name: 'Office', networks: ['10.1.0.0/16', '10.2.0.0/16'], via: 'router' }, { name: 'Home', networks: ['192.168.1.0/24'], via: 'anna' }],
  });
  assert.equal(v.internet, false);
  assert.deepEqual(v.reach, [
    { name: 'Office', nets: ['10.1.0.0/16', '10.2.0.0/16'], via: 'router' },
    { name: '', nets: ['192.168.7.0/24'], via: 'bob' },
    { name: '', nets: ['172.16.0.0/16'], via: '' },
  ]);
  assert.deepEqual(v.behind, [{ name: 'Home', nets: ['192.168.1.0/24'], via: '' }, { name: '', nets: ['192.168.50.0/24'], via: '' }]);
  const none = { full_tunnel: false, routes: [], lan: [] };
  assert.equal(networkOf('anna', { net: none, server: { pushes_full_tunnel: true } }).internet, true);

  const wg = networkOf('tablet', { peer: { name: 'tablet', allowed_ips: ['10.9.0.0/24', '192.168.60.0/24'] }, peers: [{ name: 'garage', lan: ['192.168.60.0/24'] }], defaults: { allowed_ips: ['0.0.0.0/0'] } });
  assert.deepEqual(wg.reach.map((x) => x.via), ['', 'garage']);
  assert.equal(wg.internet, false);
  assert.equal(networkOf('tablet', { peer: { name: 'tablet' }, defaults: { allowed_ips: ['0.0.0.0/0', '::/0'] } }).internet, true);
});

test('always on: red when offline, and what is said about it', () => {
  assert.deepEqual(clientPills({ online: false, alwaysOn: true }), [{ tone: 'bad', label: 'Offline' }]);
  assert.deepEqual(clientPills({ online: false }), [{ tone: 'off', label: 'Offline' }]);
  const now = new Date('2026-12-26T12:00:00Z').getTime();
  assert.equal(downText({ since: '2026-12-26T09:00:00Z' }, now), 'should always be online, but went offline 3 hours ago');
  assert.equal(downText({}, now), 'should always be online, but has never connected');
  const [r] = clientRows([{ name: 'a', address: '10.9.0.2' }], { info: { a: { note: 'In the attic', always_on: true } } });
  assert.ok(r.alwaysOn);
  assert.equal(findRows([r], { search: 'attic' }).length, 1);
});

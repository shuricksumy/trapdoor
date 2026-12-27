import { test } from 'node:test';
import assert from 'node:assert/strict';

import { serverState, totals, bars, attention, chipsFit, cardColumns } from './home.js';

const now = new Date('2026-12-23T12:00:00Z');
const ovpn = { id: 'openvpn', name: 'OpenVPN', type: 'openvpn', pki_ready: true, openvpn_version: 'OpenVPN 2.7.10', clients: 21, connected: 3 };
const wg = { id: 'wg.wg0', name: 'WireGuard wg0', type: 'wireguard', running: true, clients: 24, connected: 5 };

test('state of a server', () => {
  assert.equal(serverState(ovpn).key, 'ok');
  assert.equal(serverState({ ...ovpn, stopped: true }).label, 'Stopped');
  assert.equal(serverState({ ...ovpn, pki_ready: false }).key, 'warn');
  assert.equal(serverState({ ...ovpn, openvpn_version: '' }).key, 'bad');
  assert.equal(serverState({ ...wg, running: false }).key, 'bad');
});

test('totals over every server', () => {
  const t = totals([ovpn, wg, { ...wg, id: 'x', stopped: true, connected: 7 }]);
  assert.deepEqual(t, { servers: 3, running: 2, connected: 8, clients: 69 });
});

test('bars scale to the busiest hour', () => {
  assert.deepEqual(bars([0, 50, 100], 10), [{ x: 1, h: 5 }, { x: 2, h: 10 }]);
  assert.deepEqual(bars([0, 0]), []);
  assert.equal(bars([1, 1000000], 24)[0].h, 1); // a little traffic stays visible
});

test('attention: worst first, with where to go', () => {
  const list = [
    { ...ovpn, loops: ['mac7'], expiring: 2, ca_not_after: '2027-01-30T00:00:00Z', server_cert_end: '2027-01-02T00:00:00Z' },
    { ...wg, expiring: 1 },
    { ...wg, id: 'awg', name: 'AmneziaWG', running: false, error: 'awg not found' },
  ];
  const a = attention(list, { hosts: [{ name: 'vps' }, { name: 'nas', error: 'timeout' }], backups: { last: { ok: false, error: 'disk full' } }, now });
  assert.deepEqual(a.map((x) => x.tone), ['bad', 'bad', 'bad', 'bad', 'bad', 'warn', 'warn', 'warn']);
  assert.equal(a[0].text, 'Node nas does not answer: timeout');
  assert.equal(a[1].path, '/backups');
  assert.ok(a.some((x) => x.text === 'AmneziaWG is not running: awg not found.' && x.server === 'awg'));
  assert.ok(a.some((x) => x.text.includes('the CA expires in 38 days')));
  assert.ok(a.some((x) => x.text === 'OpenVPN: the server certificate expires in 10 days.' && x.tone === 'bad'));
  assert.ok(a.some((x) => x.text === 'OpenVPN: mac7 kept reconnecting in the last 24 hours.' && x.path === '/sessions'));
  assert.ok(a.some((x) => x.text === 'OpenVPN: 2 clients end within 30 days.' && x.path === '/clients?show=expiring'));
  assert.ok(a.some((x) => x.text === 'WireGuard wg0: 1 client ends within 30 days.' && x.path === '/clients'));
  assert.deepEqual(attention([ovpn, wg], { now }), []);
});

test('a VPN container that stopped applying changes', () => {
  const since = '2026-12-23T11:00:00Z';
  const a = attention([ovpn, wg], { hosts: [{ name: 'vps', vpn_silent_since: since }], own: { name: 'main', silentSince: since }, now });
  assert.equal(a.length, 2);
  assert.ok(a.every((x) => x.tone === 'bad' && x.path === '/nodes'));
  assert.match(a[0].text, /^Node main: its VPN container has given no sign of life since /);
  assert.match(a[1].text, /^Node vps: /);
  assert.deepEqual(attention([ovpn], { own: { name: 'main', silentSince: '' }, now }), []);
});

test('chips only for a few servers on a wide screen', () => {
  assert.equal(chipsFit(3, 1400), true);
  assert.equal(chipsFit(1, 1400), false);
  assert.equal(chipsFit(6, 1400), false);
  assert.equal(chipsFit(3, 400), false);
});

test('always-on clients that are offline, unless the reason is said already', () => {
  const now = new Date('2026-12-26T12:00:00Z');
  const s = { id: 'openvpn', name: 'Home', type: 'openvpn', pki_ready: true, openvpn_version: '2.7', refused: [{ name: 'cabin', kind: 'expired' }],
    down: [{ name: 'cabin' }, { name: 'router', label: 'Office router', since: '2026-12-26T09:00:00Z' }] };
  const got = attention([s], { now });
  assert.equal(got.length, 2);
  assert.deepEqual(got[0], { tone: 'bad', server: 'openvpn', text: 'Home: Office router should always be online, but went offline 3 hours ago.', path: '/client?name=router' });
});

test('cards fill the width with few gaps', () => {
  assert.equal(cardColumns([1, 1, 1], 4), 3);
  assert.equal(cardColumns([1, 1, 1, 1], 4), 4);
  assert.equal(cardColumns([1, 1, 1, 1, 1], 4), 3); // 3 + 2, not 4 + 1
  assert.equal(cardColumns([3, 2], 4), 3);
  assert.equal(cardColumns([2, 1, 1], 4), 4);
  assert.equal(cardColumns([6], 4), 3);
  assert.equal(cardColumns([1, 1, 1], 2), 2);
  assert.equal(cardColumns([1, 1], 1), 1);
  assert.equal(cardColumns([], 4), 1);
});

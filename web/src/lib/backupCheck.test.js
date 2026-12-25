import { test } from 'node:test';
import assert from 'node:assert/strict';

import { checkTitle, partName, partServers, howToRestore } from './backupCheck.js';

test('a backup of everything', () => {
  const r = { kind: 'machine', hostname: 'box', contents: [{ name: 'agent', servers: [{ type: 'openvpn', id: 'openvpn' }, { type: 'wireguard', id: 'wg0' }] }, { name: 'web' }, { name: 'hosts/vps' }] };
  assert.equal(checkTitle(r), 'Everything, made on box');
  assert.equal(checkTitle({ hostname: '2d57855c214b' }), 'Everything');
  assert.equal(checkTitle({}), 'Everything'); // the first backups had no kind
  assert.deepEqual(r.contents.map((p) => partName(p.name)), ['Node with the web UI', 'Admins, settings and traffic history', 'Node vps']);
  assert.equal(partServers(r.contents[0]), 'OpenVPN openvpn, WireGuard wg0');
  assert.equal(partServers(r.contents[1]), '');
  assert.match(howToRestore(r), /trapdoor restore/);
});

test('a backup of one server', () => {
  const r = { kind: 'server', server: { type: 'amneziawg', id: 'awg0', name: 'Phones' } };
  assert.equal(checkTitle(r), 'One server: Phones (AmneziaWG)');
  assert.match(howToRestore(r), /From a backup/);
});

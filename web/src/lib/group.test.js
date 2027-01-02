import test from 'node:test';
import assert from 'node:assert/strict';
import { groupNotes, groupState, isGroup, leftOutText, memberName, needsView, newMember, nextSubnet, oldProfilesText, remoteText } from './group.js';

const main = { id: 'openvpn', type: 'openvpn', main: true, synced: true, pki_ready: true, openvpn_version: '2.7', subnet: '10.8.0.0/24' };
const two = { id: 'vps.openvpn', type: 'openvpn', host: 'vps', synced: true, pki_ready: true, openvpn_version: '2.7', subnet: '10.9.0.0/24' };
const group = (...servers) => ({ id: 1, name: 'Home', servers, old_profiles: [] });
const name = (id) => (id === 'openvpn' ? 'main' : 'vps');

test('a group runs while one server does', () => {
  assert.equal(groupState(group(main, two)).key, 'ok');
  assert.deepEqual(groupState(group({ ...main, stopped: true }, two)), { key: 'warn', label: '1 of 2 running' });
  assert.equal(groupState(group({ ...main, stopped: true }, { ...two, stopped: true })).key, 'off');
  assert.equal(groupState(group({ ...main, stopped: true }, { ...two, openvpn_version: '' })).key, 'bad');
  assert.equal(isGroup({ group: group(main) }), false);
  assert.equal(isGroup({ group: group(main, two) }), true);
  assert.equal(isGroup({}), false);
});

test('the revoked client comes before everything else', () => {
  const away = { ...two, synced: false, sync_error: 'no answer', restart_pending: true };
  assert.deepEqual(groupNotes(group(main, two), name), []);
  assert.match(groupNotes(group(main, away), name)[0].text, /^vps does not have the latest changes: no answer/);
  const notes = groupNotes(group(main, { ...away, still_accepts: ['old-laptop'] }), name, () => 'Old laptop');
  assert.equal(notes[0].tone, 'bad');
  assert.match(notes[0].text, /^Old laptop is blocked but can still connect to vps/);
  assert.equal(notes.length, 2);
  const gone = { ...two, openvpn_version: '', mgmt_error: 'the node does not answer', synced: false, sync_error: 'x' };
  assert.deepEqual(groupNotes(group(main, gone), name).map((n) => n.text), ['vps does not answer. Clients connected there are shown as offline, and it gets changes when it is back.']);
});

test('the lists of an outside CA on the other servers', () => {
  const now = new Date('2027-01-10T12:00:00Z');
  const crl = (from, to, more = {}) => ({ path: 'company.pem', issuer: 'Company CA', this_update: `2027-01-${from}T00:00:00Z`, next_update: `2027-01-${to}T00:00:00Z`, ...more });
  const notes = (a, b) => groupNotes(group({ ...main, crls: [a] }, { ...two, crls: [b] }), name, undefined, now).map((n) => `${n.tone} ${n.text}`);
  assert.deepEqual(notes(crl('08', '29'), crl('08', '29')), []);
  assert.deepEqual(notes(crl('10', '30'), crl('08', '29')), []); // half a day is no reason to worry
  assert.match(notes(crl('08', '29'), crl('03', '25'))[0], /^warn The list of revoked clients on vps \(company.pem\) is older/);
  assert.match(notes(crl('08', '29'), crl('08', '11'))[0], /^bad .* ends soon\. /);
  assert.match(notes(crl('08', '29'), crl('01', '09'))[0], /^bad .* has ended\. /);
  assert.match(notes(crl('08', '29'), { path: 'company.pem', error: 'not a CRL', own: false })[0], /cannot be read: not a CRL/);
  assert.deepEqual(notes(crl('08', '29', { own: true }), crl('01', '09', { own: true })), []); // trapdoor's own
});

test('old profiles', () => {
  assert.equal(oldProfilesText(group(main, two)), '');
  assert.match(oldProfilesText({ ...group(main, two), old_profiles: ['a'] }), /^1 client needs a new profile/);
  assert.match(oldProfilesText({ ...group(main, two), old_profiles: ['a', 'b'] }), /^2 clients need/);
  assert.equal(oldProfilesText({ ...group(main), old_profiles: ['a'] }), '');
});

test('a new server: where, which port and which network', () => {
  const list = [{ ...main, group: group(main, two) }, { id: 'wg0', type: 'wireguard', subnet: '10.10.0.0/24' }, { id: 'eu.openvpn', host: 'eu', type: 'openvpn', pki_ready: false }];
  assert.equal(nextSubnet(list, main), '10.11.0.0/24');
  assert.equal(nextSubnet([], { subnet: '10.0.0.0/8' }), '10.8.0.0/16');
  assert.deepEqual(newMember(list, 'eu'), { server: 'eu.openvpn', id: '', port: 1194 });
  assert.deepEqual(newMember(list, 'vps'), { server: '', id: 'ovpn0', port: 1195 });
  assert.equal(memberName(list[0].group, 'vps.openvpn', (h) => h || 'main'), 'vps');
  const same = group(main, { ...two, id: 'ovpn0', host: undefined });
  assert.equal(memberName(same, 'ovpn0', () => 'main'), 'main (ovpn0)');
  assert.equal(remoteText('remote vpn.example.com 1194 udp'), 'vpn.example.com:1194');
});

test('what a node needs for files of the admin’s own', () => {
  const needs = (more) => ({ custom: false, outside_ca: false, allowed: false, files: [], ready: true, ...more });
  assert.equal(needsView(null), null);
  assert.equal(needsView(needs()), null); // an ordinary group sees nothing of this
  const v = needsView(needs({
    custom: true, ready: false,
    files: [
      { directive: 'client-connect', path: '/opt/vpn/log.sh' },
      { directive: 'client-disconnect', path: '/opt/vpn/log.sh', problem: '/opt/vpn/log.sh is not executable (chmod 755)' },
      { directive: 'plugin', path: '/opt/vpn/a.so', problem: '/opt/vpn/a.so is missing on this node' },
      { directive: 'client-connect', problem: 'OpenVPN runs no script without a "script-security 2" line' },
    ],
  }));
  assert.deepEqual(v.files.map((f) => [f.path, f.uses.length, f.missing, !!f.problem]), [['/opt/vpn/log.sh', 2, false, true], ['/opt/vpn/a.so', 1, true, true]]);
  assert.equal(v.files[0].problem, 'It is not executable (chmod 755)');
  assert.equal(v.other.length, 1);
  assert.deepEqual([v.filesDone, v.allowed, v.ready, v.inFolder], [false, false, false, false]);
  assert.ok(needsView(needs({ ready: false, allowed: true, files: [{ directive: 'ifconfig-pool-persist', path: 'x/ipp.txt', problem: 'the folder of x/ipp.txt is missing on this node' }] })));
  assert.equal(leftOutText(needs()), '');
  assert.match(leftOutText(needs({ left_out: ['status'] })), /: status\. trapdoor takes care of this/);
  assert.match(leftOutText(needs({ left_out: ['status', 'log', 'local'] })), /: status, log and local\. .* these /);
  const ca = needsView(needs({ outside_ca: true, allowed: true, files: [{ directive: 'ca', path: 'company.crt' }, { directive: 'crl-verify', path: 'company.pem' }] }));
  assert.deepEqual([ca.filesDone, ca.ready, ca.inFolder], [true, true, true]);
  assert.equal(needsView(needs({ problem: 'server.conf has a <ca> block', ready: false })).problem, 'server.conf has a <ca> block');
});

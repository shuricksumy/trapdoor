import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { nodeFiles, imageTag, agentPort, vpnDefaults } from './nodeSetup.js';

const remote = readFileSync(new URL('../../../docker-compose.remote.yml', import.meta.url), 'utf8');
const secrets = { agentToken: 'a'.repeat(64), passphrase: 'b'.repeat(48), joinSecret: 'c'.repeat(48) };
const base = { name: 'vps', machine: 'vps-frankfurt', url: 'https://203.0.113.5:9443', joinUrl: 'https://vpn-admin.example.com/', token: 'tdj_0123456789abcdefghijklmnop', version: 'v0.16.1', vpn: vpnDefaults() };
const env = (r) => Object.fromEntries(r.files.find((f) => f.name === '.env').text.split('\n').filter((l) => l && !l.startsWith('#')).map((l) => [l.slice(0, l.indexOf('=')), l.slice(l.indexOf('=') + 1)]));

test('image tag follows the web UI', () => {
  assert.equal(imageTag('v0.16.1'), '0.16.1');
  assert.equal(imageTag('0.16.1'), '0.16.1');
  assert.equal(imageTag('v0.16.1-3-gabc1234'), 'latest');
  assert.equal(imageTag('dev'), 'latest');
  assert.equal(imageTag(''), 'latest');
});

test('agent port from the node address', () => {
  assert.equal(agentPort('https://203.0.113.5:9443'), 9443);
  assert.equal(agentPort('https://203.0.113.5:10443'), 10443);
  assert.equal(agentPort('nonsense'), 9443);
});

test('a joining node: remote compose, filled-in .env', () => {
  const r = nodeFiles(base, remote, secrets);
  assert.deepEqual(r.errors, {});
  assert.deepEqual(r.files.map((f) => f.name), ['docker-compose.yml', '.env']);
  assert.ok(r.files[0].text.includes('TD_AGENT_TLS: auto'));
  const e = env(r);
  assert.equal(e.TD_JOIN_URL, 'https://vpn-admin.example.com', 'no trailing slash');
  assert.equal(e.TD_JOIN_TOKEN, base.token);
  assert.equal(e.TD_NODE_NAME, 'vps');
  assert.equal(e.TD_NODE_URL, 'https://203.0.113.5:9443');
  assert.equal(e.TD_MACHINE, 'vps-frankfurt');
  assert.equal(e.TD_AGENT_TOKEN, secrets.agentToken);
  assert.equal(e.TD_IMAGE, 'ghcr.io/shuricksumy/trapdoor:0.16.1');
  assert.equal(e.AGENT_PORT, '9443');
  assert.ok(!('WG_PORT' in e));
  assert.ok(r.steps.some(([, c]) => c === 'docker compose up -d'));
});

test('VPN servers and a custom agent port', () => {
  const r = nodeFiles({ ...base, url: 'https://203.0.113.5:10443', vpn: { ...vpnDefaults(), ovpnProto: 'both', wg: true, nat: false } }, remote, secrets);
  assert.deepEqual(r.errors, {});
  const e = env(r);
  assert.equal(e.AGENT_PORT, '10443');
  assert.equal(e.WG_PORT, '51820');
  assert.equal(e.VPN_NAT_SUBNET, '');
  assert.ok(r.files[0].text.includes('      - "${VPN_PORT:-1194}:1194/tcp"'));
});

test('what is missing is reported, nothing rendered', () => {
  const r = nodeFiles({ ...base, name: '', url: 'https://203.0.113.5', joinUrl: 'http://127.0.0.1:8080' }, remote, secrets);
  assert.ok(r.errors.node && r.errors.nodeUrl && r.errors.joinUrl);
  assert.deepEqual(r.files, []);
});

test('a node that connects to this web UI: no address, no agent port', () => {
  const r = nodeFiles({ ...base, connect: 'out', url: '', version: '0.25.0' }, remote, secrets);
  assert.deepEqual(r.errors, {});
  const e = env(r);
  assert.ok(!('TD_NODE_URL' in e) && !('AGENT_PORT' in e) && !r.files[0].text.includes(':9443/tcp'));
  assert.equal(e.TD_AGENT_LISTEN, '127.0.0.1:9443');
  assert.ok(nodeFiles({ ...base, connect: 'out', url: '', version: '0.25.0', joinUrl: 'http://127.0.0.1:8080' }, remote, secrets).errors.joinUrl);
});

test('the web UI’s key is in the files of both ways', () => {
  const webKey = 'sha256:' + 'a1'.repeat(32);
  for (const n of [{ connect: 'out', url: '' }, { connect: 'in' }]) {
    const r = nodeFiles({ ...base, ...n, version: '0.26.0', webKey }, remote, secrets);
    assert.deepEqual(r.errors, {});
    assert.equal(env(r).TD_JOIN_FINGERPRINT, webKey);
    assert.ok(r.files[0].text.includes('TD_JOIN_FINGERPRINT: ${TD_JOIN_FINGERPRINT:-}'));
  }
});

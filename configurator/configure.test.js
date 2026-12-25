import { test } from 'node:test';
import assert from 'node:assert/strict';
import { defaults, render, validate, hex, newSecrets, ports, steps, dropLine, L } from './configure.js';
import { presets, templates, secrets } from './presets.mjs';

const file = (r, n) => r.files.find((f) => f.name === n)?.text;
const envOf = (r) => Object.fromEntries(file(r, '.env').split('\n').filter((l) => l && !l.startsWith('#')).map((l) => [l.slice(0, l.indexOf('=')), l.slice(l.indexOf('=') + 1)]));

test('every preset renders', () => {
  for (const [name, o] of Object.entries(presets)) {
    const r = render(o, templates, secrets);
    assert.deepEqual(r.errors, {}, name);
    assert.ok(file(r, 'docker-compose.yml').startsWith('# Made with the trapdoor configurator'), name);
  }
});

test('defaults: only OpenVPN UDP is published, the rest of the file is the repository’s', () => {
  const r = render(defaults(), templates, secrets);
  const c = file(r, 'docker-compose.yml');
  assert.ok(c.includes(L.udp));
  for (const l of [L.tcp, L.ovpn2, L.wg, L.awg]) assert.ok(!c.includes(l), l);
  assert.ok(c.includes(L.backups), 'the backups line stays commented');
  // nothing else changed: dropping the same lines from the template gives the same text
  let t = templates['docker-compose.yml'];
  for (const l of [L.tcp, '      # Server → Protocol "UDP + TCP" (OpenVPN 2.7): publish the same port for TCP too', L.ovpn2Note, L.ovpn2, L.wgNote, L.wg, L.awgNote, L.awg]) t = dropLine(t, l);
  assert.equal(c.split('\n').slice(2).join('\n'), t);
  const e = envOf(r);
  assert.equal(e.TD_AGENT_TOKEN, secrets.agentToken);
  assert.equal(e.WEB_BIND, '127.0.0.1:8080');
  assert.equal(e.VPN_NAT_SUBNET, 'auto');
  assert.equal(e.TD_IMAGE, 'ghcr.io/shuricksumy/trapdoor:latest');
  for (const k of ['WG_PORT', 'AWG_PORT', 'VPN2_PORT', 'TD_JOIN_SECRET', 'TD_BACKUP_PASSPHRASE', 'COMPOSE_FILE']) assert.ok(!(k in e), k);
  assert.equal(r.files.length, 2);
});

test('everything on, behind Traefik', () => {
  const r = render(presets['all-full'], templates, secrets);
  const c = file(r, 'docker-compose.yml');
  for (const l of [L.ovpn2, L.wg, L.awg]) assert.ok(c.includes(l), l);
  assert.ok(c.includes('      - "${VPN_PORT:-1194}:1194/tcp"'));
  assert.ok(c.includes('      - ./backups:/data/backups'));
  const tr = file(r, 'docker-compose.traefik.yml');
  assert.ok(tr.includes('      - traefik.http.routers.trapdoor.tls.certresolver=letsencrypt'));
  assert.ok(!tr.includes(L.resolver));
  const e = envOf(r);
  assert.equal(e.COMPOSE_FILE, 'docker-compose.yml:docker-compose.traefik.yml');
  assert.equal(e.TD_HOSTNAME, 'vpn-admin.example.com');
  assert.equal(e.TD_PUBLIC_URL, 'https://vpn-admin.example.com');
  assert.equal(e.VPN_PROTO, 'udp');
  assert.equal(e.VPN_NAT_SUBNET, '');
  assert.equal(e.TD_BACKUP_PASSPHRASE, secrets.passphrase);
  assert.equal(e.TD_JOIN_SECRET, secrets.joinSecret);
  assert.equal(e.TD_MACHINE, 'Home server');
  assert.equal(e.TD_TZ, 'Europe/Berlin');
  assert.equal(e.TD_IMAGE, 'ghcr.io/shuricksumy/trapdoor:0.16');
  assert.ok(!('WEB_BIND' in e));
});

test('a node joins by itself', () => {
  const r = render(presets['node-join'], templates, secrets);
  const c = file(r, 'docker-compose.yml');
  assert.ok(c.includes('from the repository\'s docker-compose.remote.yml'));
  assert.ok(c.includes('      - "${VPN_PORT:-1194}:1194/tcp"'));
  assert.ok(c.includes('TD_AGENT_TLS: auto'));
  const e = envOf(r);
  assert.equal(e.TD_JOIN_URL, 'https://vpn-admin.example.com');
  assert.equal(e.TD_NODE_URL, 'https://203.0.113.5:9443');
  assert.equal(e.TD_NODE_NAME, 'vps');
  assert.equal(e.AGENT_BIND, '100.64.0.2');
  assert.equal(e.VPN2_PROTO, 'udp');
  assert.ok(!('TD_TZ' in e) && !('WEB_BIND' in e));
  const s = steps(presets['node-join']).map(([, cmd]) => cmd).join('\n');
  assert.ok(s.includes("sudo ufw allow from <web UI's address> to any port 9443 proto tcp"));
  assert.ok(!s.includes('user add'));
});

test('a node added by hand gets no join lines', () => {
  const r = render(presets['node-by-hand'], templates, secrets);
  const e = envOf(r);
  assert.ok(!('TD_JOIN_URL' in e));
  assert.ok(steps(presets['node-by-hand']).some(([, c]) => c === 'docker compose exec agent trapdoor agent-cert'));
});

test('validation', () => {
  const v = (o) => validate({ ...defaults(), ...o });
  assert.deepEqual(v({}), {});
  assert.ok(v({ ovpnPort: 0 }).ovpnPort);
  assert.ok(v({ ovpnPort: '' }).ovpnPort);
  assert.ok(v({ ovpnPort: '1194x' }).ovpnPort);
  assert.ok(v({ wg: true, wgPort: 1194 }).wgPort, 'UDP 1194 twice');
  assert.deepEqual(v({ wg: true, wgPort: 1194, ovpnProto: 'tcp' }), {}, 'TCP and UDP may share a number');
  assert.ok(v({ ovpnProto: 'tcp', ovpnPort: 8080 }).webPort, 'the web UI port is TCP too');
  assert.ok(v({ tz: 'Europe/Berlin\nX=1' }).tz);
  assert.ok(v({ tz: '$(id)' }).tz);
  assert.ok(v({ tag: 'latest;rm' }).tag);
  assert.ok(v({ machine: 'a#b' }).machine);
  assert.ok(v({ node: 'Main' }).node);
  assert.ok(v({ web: 'traefik', hostname: 'localhost' }).hostname);
  assert.deepEqual(v({ web: 'traefik', hostname: 'vpn.example.com' }), {});
  assert.ok(v({ web: 'traefik', hostname: 'vpn.example.com', certResolver: 'a b' }).certResolver);
  assert.ok(v({ webBind: 'localhost' }).webBind);
  const n = { layout: 'node', node: 'vps', joinUrl: 'https://vpn-admin.example.com', joinToken: 'tdj_0123456789abcdefghijklmnop', nodeUrl: 'https://203.0.113.5:9443' };
  assert.deepEqual(v(n), {});
  assert.ok(v({ ...n, joinUrl: 'http://vpn-admin.example.com' }).joinUrl);
  assert.ok(v({ ...n, joinUrl: 'https://x.example.com/$HOME' }).joinUrl);
  assert.ok(v({ ...n, nodeUrl: 'https://203.0.113.5' }).nodeUrl, 'needs the port');
  assert.ok(v({ ...n, joinToken: 'short' }).joinToken);
  assert.ok(v({ ...n, node: '' }).node);
  assert.ok(v({ ...n, ovpnProto: 'tcp', ovpnPort: 9443 }).agentPort);
  assert.deepEqual(v({ ...n, join: false, joinUrl: '', joinToken: '', nodeUrl: '' }), {});
  assert.deepEqual(render({ ...defaults(), ovpnPort: 0 }, templates, secrets).files, []);
});

test('a changed compose file fails loudly', () => {
  const t = { ...templates, 'docker-compose.yml': templates['docker-compose.yml'].replace(L.wg, L.wg + ' ') };
  assert.throws(() => render(defaults(), t, secrets), /expected the line/);
});

test('secrets', () => {
  let i = 0;
  const rand = (b) => b.forEach((_, j) => (b[j] = i++ & 255));
  assert.equal(hex(3, rand), '000102');
  const s = newSecrets((b) => b.fill(0xab));
  assert.equal(s.agentToken.length, 64);
  assert.ok(s.joinSecret.length >= 24, 'TD_JOIN_SECRET needs 24 characters');
  assert.match(s.passphrase, /^[0-9a-f]{48}$/);
});

test('ports and firewall lines', () => {
  const o = { ...defaults(), ovpnProto: 'both', wg: true };
  assert.deepEqual(ports(o), [[1194, 'udp', 'OpenVPN'], [1194, 'tcp', 'OpenVPN'], [51820, 'udp', 'WireGuard']]);
  const cmds = steps(o).map(([, c]) => c).filter(Boolean);
  assert.ok(cmds.includes('sudo ufw allow 1194/tcp') && cmds.includes('sudo ufw allow 51820/udp'));
  assert.ok(cmds.includes('ssh -L 8080:127.0.0.1:8080 you@your-server'));
});

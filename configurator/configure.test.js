import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { defaults, render, validate, hex, newSecrets, parseEnv, ports, readEnv, steps, dropLine, L } from './configure.js';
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
  const n = { layout: 'node', connect: 'in', node: 'vps', joinUrl: 'https://vpn-admin.example.com', joinToken: 'tdj_0123456789abcdefghijklmnop', nodeUrl: 'https://203.0.113.5:9443' };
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

test('single sign-on', () => {
  const o = presets['all-sso'];
  const r = render(o, templates, secrets);
  const e = envOf(r);
  assert.equal(e.TD_PUBLIC_URL, 'https://vpn-admin.example.com');
  assert.equal(e.TD_OIDC_ISSUER, 'https://auth.example.com');
  assert.equal(e.TD_OIDC_CLIENT_ID, 'trapdoor');
  assert.equal(e.TD_OIDC_CLIENT_SECRET, "'p@ss $word #1'", 'quoted: compose would read $ and #');
  assert.equal(e.TD_OIDC_GROUPS, 'admin,vpn-admins');
  assert.equal(e.TD_OIDC_VIEWER_GROUPS, 'family');
  assert.ok(steps(o).some(([, c]) => c === 'https://vpn-admin.example.com/api/v1/auth/oidc/callback'));
  assert.ok(validate({ ...o, publicUrl: '' }).publicUrl, 'the callback needs the address');
  assert.deepEqual(validate({ ...o, publicUrl: '', web: 'traefik', hostname: 'vpn.example.com' }), {});
  assert.ok(validate({ ...o, ssoIssuer: 'auth.example.com' }).ssoIssuer);
  assert.ok(validate({ ...o, ssoClientSecret: '' }).ssoClientSecret);
  assert.match(validate({ ...o, ssoClientSecret: '$pbkdf2-sha512$310000$abc' }).ssoClientSecret, /hash/);
  assert.ok(!('TD_OIDC_ISSUER' in envOf(render(defaults(), templates, secrets))));
});

const fresh = { agentToken: 'f'.repeat(64), passphrase: 'e'.repeat(48), joinSecret: 'd'.repeat(48) };

test('every preset survives opening its .env: same files again', () => {
  for (const [name, o] of Object.entries(presets)) {
    const a = render(o, templates, secrets);
    const back = readEnv(file(a, '.env'), fresh);
    assert.equal(back.error, undefined, name);
    assert.deepEqual(back.notes, [], name);
    assert.deepEqual(render(back.options, templates, back.secrets).files, a.files, name);
  }
});

test('add WireGuard to an existing setup: secrets and unknown settings stay', () => {
  const text = file(render({ ...defaults(), passphrase: true }, templates, secrets), '.env') + 'TD_SESSION_IDLE=2h # short\nOPENVPN_DIR="/srv/my vpn"\nTD_SCRIPTS=\n';
  const { options, secrets: s, notes } = readEnv(text, fresh);
  assert.equal(options.wg, false);
  const r = render({ ...options, wg: true }, templates, s);
  const e = envOf(r);
  assert.equal(e.WG_PORT, '51820');
  assert.equal(e.TD_AGENT_TOKEN, secrets.agentToken);
  assert.equal(e.TD_BACKUP_PASSPHRASE, secrets.passphrase);
  assert.equal(e.TD_SESSION_IDLE, '2h');
  assert.equal(e.OPENVPN_DIR, '"/srv/my vpn"');
  assert.ok(notes.some((n) => n.includes('TD_SESSION_IDLE') && n.includes('OPENVPN_DIR')));
  assert.ok(file(r, 'docker-compose.yml').includes(L.wg));
  const cmds = r.steps.map(([, c]) => c).filter(Boolean).join('\n');
  assert.ok(cmds.includes('.bak') && !cmds.includes('user add') && !cmds.includes('mkdir -p trapdoor'));
});

test('a .env made from .env.example: what its compose file publishes stays published', () => {
  const example = readFileSync(new URL('../.env.example', import.meta.url), 'utf8').replace('TD_AGENT_TOKEN=', "TD_AGENT_TOKEN='my own $ecret'");
  const { options, secrets: s, notes } = readEnv(example, fresh);
  assert.deepEqual(validate(options), {});
  assert.deepEqual([options.layout, options.ovpn2, options.ovpn2Port, options.wg, options.awg, options.passphrase, options.sso], ['all', true, '1195', true, true, false, false]);
  assert.equal(envOf(render(options, templates, s)).TD_AGENT_TOKEN, "'my own $ecret'");
  assert.ok(notes.some((n) => n.includes('UDP + TCP')), 'what .env cannot tell is said');
  const short = readEnv('TD_AGENT_TOKEN=x\nWG_PORT=443\n', fresh).options;
  assert.deepEqual([short.wgPort, short.awg, short.awgPort, short.ovpn2Port], ['443', true, 51830, 1195], 'defaults of the compose file');
});

test('what the form has no field for is kept', () => {
  const { options, secrets: s, notes } = readEnv(
    'TD_AGENT_TOKEN=x\nTD_IMAGE=registry.example.com/trapdoor@sha256:abc\nVPN_NAT_SUBNET=10.8.0.0/24\nTD_COOKIE_SECURE=false\n' +
      'COMPOSE_FILE=docker-compose.yml:docker-compose.traefik.yml:my.yml\nTD_HOSTNAME=vpn.example.com\nTD_PUBLIC_URL=https://other.example.com/', fresh);
  const e = envOf(render(options, templates, s));
  assert.equal(e.TD_IMAGE, 'registry.example.com/trapdoor@sha256:abc');
  assert.equal(e.VPN_NAT_SUBNET, '10.8.0.0/24');
  assert.equal(e.TD_COOKIE_SECURE, 'false');
  assert.equal(e.COMPOSE_FILE, 'docker-compose.yml:docker-compose.traefik.yml:my.yml');
  assert.equal(e.TD_PUBLIC_URL, 'https://other.example.com');
  assert.deepEqual(notes.filter((n) => !n.startsWith('Not in this file')), [
    'The image stays registry.example.com/trapdoor@sha256:abc; the image tag field is not used.',
    'Your own compose files stay in COMPOSE_FILE: my.yml.',
  ]);
  assert.equal(readEnv('TD_AGENT_TOKEN=x\nVPN_NAT_SUBNET=\n', fresh).options.nat, false);
  assert.equal(readEnv('TD_AGENT_TOKEN=x\n', fresh).options.nat, true);
});

test('files that are not a trapdoor .env, and one without a token', () => {
  assert.ok(readEnv('', fresh).error);
  assert.ok(readEnv('services:\n  web:\n', fresh).error);
  const r = readEnv('VPN_PORT=1194\n', fresh);
  assert.equal(r.secrets.agentToken, fresh.agentToken);
  assert.ok(r.notes.some((n) => n.includes('TD_AGENT_TOKEN')));
});

test('parseEnv reads values as compose does', () => {
  const v = parseEnv('A=1\r\n# B=2\nexport C = x y # note\nD="q # \\" z" # c\nE=\'$x\'\nF="two\nlines"\nG=a#b\nA=3\nH=\nI= # nothing');
  assert.deepEqual(Object.fromEntries(Object.entries(v).map(([k, x]) => [k, x.value])), { A: '3', C: 'x y', D: 'q # \\" z', E: '$x', F: 'two\nlines', G: 'a#b', H: '', I: '' });
  assert.equal(v.F.line, 'F="two\nlines"');
});

test('the plan changes only the steps', () => {
  for (const [name, o] of Object.entries(presets)) {
    const files = render(o, templates, secrets).files;
    for (const plan of ['many', 'group']) assert.deepEqual(render({ ...o, plan, tag: o.tag === '0.16' ? '0.24' : o.tag }, templates, secrets).files.map((f) => f.text.replaceAll('trapdoor:0.24', 'trapdoor:0.16')), files.map((f) => f.text), `${name} ${plan}`);
  }
  const text = (o) => steps(o).map(([what]) => what ?? '').join('\n');
  assert.ok(!/Another machine|Make a group/.test(text(presets['all-default'])));
  assert.match(text({ ...presets['all-default'], plan: 'many' }), /Another machine/);
  assert.ok(!text({ ...presets['node-join'], plan: 'many' }).includes('Make a group'));
  assert.match(text({ ...presets['node-join'], plan: 'group', ovpnPort: 1200 }), /Make a group.*port 1200/);
});

test('a server group needs 0.24', () => {
  const tag = (t, plan = 'group') => validate({ ...defaults(), plan, tag: t }).tag;
  for (const t of ['0.9', '0.16.1', '0.23', '0.23.7']) assert.match(tag(t), /0\.24/, t);
  for (const t of ['latest', '0.24', '0.24.0', '0.30', '1.0', 'a1b2c3d']) assert.equal(tag(t), undefined, t);
  assert.equal(tag('0.23.7', 'many'), undefined);
});

test('files of the admin’s own in a group, and scripts in the web UI', () => {
  const o = presets['node-own-files'];
  const text = (x) => file(render(x, templates, secrets), '.env');
  assert.match(text(o), /^TD_GROUP_CUSTOM_CONFIG=on$/m);
  assert.match(text(o), /^TD_SCRIPTS=on$/m);
  assert.ok(!/TD_GROUP_CUSTOM_CONFIG|TD_SCRIPTS/.test(text(presets['node-out']) + text({ ...presets['all-default'], ownFiles: true }))); // the first machine needs no permission
  assert.match(steps(o).map(([w]) => w ?? '').join('\n'), /Put your own files on this machine/);
  assert.match(validate({ ...o, tag: '0.28' }).tag, /0\.29/);
  assert.equal(validate({ ...o, tag: '0.29' }).tag, undefined);
  const back = readEnv(text(o), fresh).options;
  assert.deepEqual([back.plan, back.ownFiles, back.scripts], ['group', true, true]);
  // the first machine's own setting, e.g. as a member of another group, is kept as it is
  assert.match(text(readEnv(text(presets['all-default']) + 'TD_GROUP_CUSTOM_CONFIG=on\n', fresh).options), /^TD_GROUP_CUSTOM_CONFIG=on$/m);
});

test('opening a .env tells one machine from several', () => {
  const plan = (o) => readEnv(file(render(o, templates, secrets), '.env'), fresh).options.plan;
  assert.deepEqual([presets['all-default'], presets['all-full'], presets['node-join']].map(plan), ['one', 'many', 'many']);
});

test('the agent port: a provider firewall or a private address, never ufw', () => {
  const text = (agentBind) => steps({ ...presets['node-join'], agentBind }).flat().filter(Boolean).join('\n');
  for (const ip of ['0.0.0.0', '203.0.113.5', '100.63.0.1', '100.128.0.1', '172.32.0.1']) assert.match(text(ip), /only from the web UI’s machine[^]*nc -vz -w 5 <this machine's address> 9443/, ip);
  for (const ip of ['100.64.0.2', '100.127.1.1', '10.0.0.5', '192.168.1.5', '172.20.0.1']) assert.ok(text(ip).includes(`listens only on ${ip}, TCP 9443`) && !text(ip).includes('nc -vz'), ip);
  assert.ok(!/ufw allow.*9443/.test(text('0.0.0.0') + text('10.0.0.5')));
});

test('a node that connects out: no agent port anywhere', () => {
  const o = presets['node-out'];
  const r = render(o, templates, secrets);
  const e = envOf(r);
  assert.ok(!file(r, 'docker-compose.yml').includes('AGENT_PORT:-') && !('AGENT_PORT' in e) && !('AGENT_BIND' in e) && !('TD_NODE_URL' in e));
  assert.deepEqual([e.TD_AGENT_LISTEN, e.TD_JOIN_URL, e.TD_NODE_NAME], ['127.0.0.1:9443', 'https://vpn-admin.example.com', 'vps']);
  const s = steps(o).flat().filter(Boolean).join('\n');
  assert.ok(!/9443|nc -vz/.test(s) && /Nothing to open for the agent/.test(s));
  assert.deepEqual(Object.keys(validate({ ...o, joinUrl: '', joinToken: '', node: '' })).sort(), ['joinToken', 'joinUrl', 'node']);
  assert.match(validate({ ...o, tag: '0.24.0' }).tag, /0\.25/);
  assert.deepEqual(validate({ ...o, tag: '0.25', joinFingerprint: '' }), {});
  // The web UI's key: an older image would not check it, so it is not offered there.
  assert.equal(e.TD_JOIN_FINGERPRINT, o.joinFingerprint);
  assert.match(validate({ ...o, tag: '0.25.1' }).tag, /0\.26/);
  assert.deepEqual(validate({ ...o, tag: '0.26.0' }), {});
  assert.ok(validate({ ...o, joinFingerprint: 'sha256:12' }).joinFingerprint);
  assert.ok(!('TD_JOIN_FINGERPRINT' in envOf(render({ ...o, joinFingerprint: '' }, templates, secrets))));
  assert.equal(validate({ ...presets['node-join'], tag: '0.24.0' }).tag, undefined);
});

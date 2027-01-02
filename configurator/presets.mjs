// Option sets that cover every edit; the tests and CI (check.mjs + docker compose config) render them.
import { readFileSync } from 'node:fs';
import { defaults } from './configure.js';

const root = new URL('../', import.meta.url);
export const templates = Object.fromEntries(
  ['docker-compose.yml', 'docker-compose.traefik.yml', 'docker-compose.remote.yml'].map((f) => [f, readFileSync(new URL(f, root), 'utf8')]),
);

export const secrets = { agentToken: 'a'.repeat(64), passphrase: 'b'.repeat(48), joinSecret: 'c'.repeat(48) };

export const presets = {
  'all-default': defaults(),
  'all-full': {
    ...defaults(), tz: 'Europe/Berlin', tag: '0.16', ovpnProto: 'both', ovpn2: true, ovpn2Port: 443, ovpn2Proto: 'tcp',
    wg: true, awg: true, nat: false, machine: 'Home server', node: 'main', web: 'traefik', hostname: 'vpn-admin.example.com',
    traefikNetwork: 'proxy', certResolver: 'letsencrypt', backupFolder: true, passphrase: true, joinSecret: true,
  },
  'all-tcp-local': { ...defaults(), ovpnProto: 'tcp', ovpnPort: 443, wg: true, webBind: '0.0.0.0', webPort: 8081 },
  'all-sso': {
    ...defaults(), publicUrl: 'https://vpn-admin.example.com', sso: true, ssoIssuer: 'https://auth.example.com', ssoClientSecret: 'p@ss $word #1',
    ssoGroups: 'admin, vpn-admins', ssoViewerGroups: 'family',
  },
  'node-out': { ...defaults(), layout: 'node', wg: true, node: 'vps', machine: 'vps', joinUrl: 'https://vpn-admin.example.com', joinToken: 'tdj_0123456789abcdefghijklmnop', joinFingerprint: 'sha256:' + '0123456789abcdef'.repeat(4) },
  'node-own-files': { ...defaults(), plan: 'group', layout: 'node', node: 'office', joinUrl: 'https://vpn-admin.example.com', joinToken: 'tdj_0123456789abcdefghijklmnop', ownFiles: true, scripts: true },
  'node-by-hand': { ...defaults(), layout: 'node', connect: 'in', join: false, node: 'vps' },
  'node-join': {
    ...defaults(), layout: 'node', connect: 'in', ovpnProto: 'both', ovpn2: true, ovpn2Proto: 'udp', ovpn2Port: 1195, wg: true, awg: true, nat: false,
    node: 'vps', machine: 'vps', agentBind: '100.64.0.2', joinUrl: 'https://vpn-admin.example.com',
    joinToken: 'tdj_0123456789abcdefghijklmnop', nodeUrl: 'https://203.0.113.5:9443',
  },
};

// trapdoor configurator: options → docker-compose.yml, .env and the next commands.
//
// The compose files are the repository's own (docker-compose.yml,
// docker-compose.traefik.yml, docker-compose.remote.yml), copied into the page
// when it is built. Most choices end up in .env; the few that cannot (a port
// line more or less) are edits of exact lines, and an edit whose line is gone
// throws, so a changed compose file fails the tests instead of producing a
// wrong file. Everything runs in the browser: no network, no storage.
//
// build.mjs turns this file into a classic script (drops the `export`s), so
// the page also works when saved and opened from disk.

export const IMAGE = 'ghcr.io/shuricksumy/trapdoor';

export const defaults = () => ({
  plan: 'one', // one machine | many: several with one web UI | group: several with the same OpenVPN clients; only changes the steps
  layout: 'all', // all: web UI + agent + vpn on one machine; node: agent + vpn, managed by a web UI elsewhere
  tz: 'UTC',
  tag: 'latest',
  ovpnPort: 1194,
  ovpnProto: 'udp', // udp | tcp | both (OpenVPN 2.7: one server on UDP and TCP)
  ovpn2: false,
  ovpn2Port: 443,
  ovpn2Proto: 'tcp',
  wg: false,
  wgPort: 51820,
  awg: false,
  awgPort: 51830,
  nat: true,
  machine: '',
  node: '',
  // all-in-one
  web: 'local', // local: a port on the host (SSH tunnel or your own proxy) | traefik
  webBind: '127.0.0.1',
  webPort: 8080,
  hostname: '',
  traefikNetwork: 'proxy',
  certResolver: '',
  backupFolder: false,
  passphrase: false,
  joinSecret: false,
  publicUrl: '', // the web UI's HTTPS address; behind Traefik empty means https://<hostname>
  sso: false, // sign in with Authelia or another OIDC provider (docs/oidc.md)
  ssoIssuer: '',
  ssoClientId: 'trapdoor',
  ssoClientSecret: '',
  ssoGroups: 'admin',
  ssoViewerGroups: '',
  // node
  agentBind: '0.0.0.0',
  agentPort: 9443,
  connect: 'out', // out: the node connects to the web UI, no open agent port (0.25) | in: the web UI connects to the node
  join: true, // for in: with a join token; false: added by hand
  joinUrl: '',
  joinToken: '',
  joinFingerprint: '', // the web UI's key, checked by the node (0.26)
  nodeUrl: '',
  ownFiles: false, // in a group: take over the main server's own scripts, plugins and CA (0.29)
  scripts: false, // edit scripts in the web UI
  // Only from an existing .env (readEnv): what the form has no field for
  update: false, // the setup exists: other next steps
  cookieSecure: true,
  natSubnet: '', // a CIDR instead of auto
  image: '', // an image that is not ghcr.io/shuricksumy/trapdoor:<tag>
  composeFiles: [], // more files in COMPOSE_FILE
  extra: [], // other settings, [[name, the line as it was]]
});

/** A random hex string of n bytes. rand fills a Uint8Array (crypto.getRandomValues). */
export function hex(n, rand) {
  const b = new Uint8Array(n);
  rand(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
}

/** The secrets a setup needs, made in the browser. */
export const newSecrets = (rand) => ({
  agentToken: hex(32, rand),
  passphrase: hex(24, rand),
  joinSecret: hex(24, rand),
});

const re = {
  tz: /^(UTC|[A-Za-z]+(\/[A-Za-z0-9_+-]+){1,2})$/,
  tag: /^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$/,
  host: /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i,
  word: /^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/,
  node: /^[a-z][a-z0-9-]{0,30}$/, // as the web UI's hostPattern
  machine: /^[A-Za-z0-9][A-Za-z0-9 ._-]{0,39}$/,
  ipv4: /^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/,
  token: /^[A-Za-z0-9_-]{24,200}$/,
  clientId: /^[A-Za-z0-9_.~-]{1,100}$/,
  groups: /^[A-Za-z0-9_.@:-]+( *, *[A-Za-z0-9_.@:-]+)*$/,
};

// Private networks, with Tailscale's 100.64.0.0/10.
const privateIP = /^(10\.|127\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.)/;

/** A node that connects to the web UI by itself. */
const dialsOut = (o) => o.layout === 'node' && o.connect === 'out';

const port = (v) => Number.isInteger(+v) && +v >= 1 && +v <= 65535 && String(v).trim() !== '';

function httpsURL(v, needPort) {
  if (!/^https:\/\/[^\s"'$#\\]+$/.test(v)) return false;
  try {
    const u = new URL(v);
    if (u.protocol !== 'https:' || u.username || u.password || u.search || u.hash) return false;
    if (needPort && (!u.port || (u.pathname !== '/' && u.pathname !== ''))) return false;
    return true;
  } catch {
    return false;
  }
}

/** The ports published for VPN clients (and the agent API), as [port, proto, what]. */
export function ports(o) {
  const p = [];
  if (o.ovpnProto !== 'tcp') p.push([+o.ovpnPort, 'udp', 'OpenVPN']);
  if (o.ovpnProto !== 'udp') p.push([+o.ovpnPort, 'tcp', 'OpenVPN']);
  if (o.ovpn2) p.push([+o.ovpn2Port, o.ovpn2Proto, 'second OpenVPN server']);
  if (o.wg) p.push([+o.wgPort, 'udp', 'WireGuard']);
  if (o.awg) p.push([+o.awgPort, 'udp', 'AmneziaWG']);
  return p;
}

/** Problems with the options, as { field: message }; empty when they are fine. */
export function validate(o) {
  const e = {};
  if (!re.tz.test(o.tz)) e.tz = 'A time zone like Europe/Berlin or UTC.';
  if (!re.tag.test(o.tag)) e.tag = 'latest, or a release like 0.16 or 0.16.1.';
  else if (o.plan === 'group' && !o.image && /^0\.(\d|1\d|2[0-3])(\.|$)/.test(o.tag)) e.tag = 'A server group needs 0.24 or newer.';
  else if (dialsOut(o) && !o.image && /^0\.(\d|1\d|2[0-4])(\.|$)/.test(o.tag)) e.tag = 'A node that connects to the web UI needs 0.25 or newer.';
  else if (o.layout === 'node' && o.joinFingerprint && !o.image && /^0\.(\d|1\d|2[0-5])(\.|$)/.test(o.tag)) e.tag = 'Checking the web UI’s key needs 0.26 or newer.';
  if (o.layout === 'node' && o.ownFiles && !o.image && /^0\.(\d|1\d|2[0-8])(\.|$)/.test(o.tag)) e.tag ??= 'Files of your own in a group need 0.29 or newer.';
  if (!port(o.ovpnPort)) e.ovpnPort = 'A port from 1 to 65535.';
  if (o.ovpn2 && !port(o.ovpn2Port)) e.ovpn2Port = 'A port from 1 to 65535.';
  if (o.wg && !port(o.wgPort)) e.wgPort = 'A port from 1 to 65535.';
  if (o.awg && !port(o.awgPort)) e.awgPort = 'A port from 1 to 65535.';
  if (o.machine && !re.machine.test(o.machine)) e.machine = 'Letters, digits, spaces, dots, dashes; up to 40.';
  if (o.node && !re.node.test(o.node)) e.node = 'Lower case letters, digits and dashes, starting with a letter.';

  const taken = new Map();
  const names = { ovpnPort: 'OpenVPN', ovpn2Port: 'the second OpenVPN server', wgPort: 'WireGuard', awgPort: 'AmneziaWG' };
  const add = (p, proto, field) => {
    const k = `${p}/${proto}`;
    if (taken.has(k)) e[field] ??= `${proto.toUpperCase()} ${p} is already used by ${taken.get(k)}.`;
    else taken.set(k, names[field] ?? (field === 'webPort' ? 'the web UI' : 'the agent API'));
  };
  if (o.ovpnProto !== 'tcp') add(+o.ovpnPort, 'udp', 'ovpnPort');
  if (o.ovpnProto !== 'udp') add(+o.ovpnPort, 'tcp', 'ovpnPort');
  if (o.ovpn2) add(+o.ovpn2Port, o.ovpn2Proto, 'ovpn2Port');
  if (o.wg) add(+o.wgPort, 'udp', 'wgPort');
  if (o.awg) add(+o.awgPort, 'udp', 'awgPort');

  if (o.layout === 'all') {
    if (o.web === 'local') {
      if (!re.ipv4.test(o.webBind)) e.webBind = 'An IPv4 address: 127.0.0.1 keeps it on this machine.';
      if (!port(o.webPort)) e.webPort = 'A port from 1 to 65535.';
      else add(+o.webPort, 'tcp', 'webPort');
    } else {
      if (!re.host.test(o.hostname)) e.hostname = 'A host name like vpn-admin.example.com.';
      if (!re.word.test(o.traefikNetwork)) e.traefikNetwork = 'The name of your Traefik network.';
      if (o.certResolver && !re.word.test(o.certResolver)) e.certResolver = 'A name like letsencrypt, or empty.';
    }
    if (o.publicUrl && !httpsURL(o.publicUrl, false)) e.publicUrl = 'An address like https://vpn-admin.example.com, or empty.';
    if (o.sso) {
      if (o.web === 'local' && !o.publicUrl) e.publicUrl = 'Single sign-on needs the web UI’s HTTPS address.';
      if (!httpsURL(o.ssoIssuer, false)) e.ssoIssuer = 'The provider’s address, like https://auth.example.com.';
      if (!re.clientId.test(o.ssoClientId)) e.ssoClientId = 'The client_id registered at the provider.';
      if (!o.ssoClientSecret || /['\r\n]/.test(o.ssoClientSecret)) e.ssoClientSecret = 'The client secret in plain text (not its hash).';
      else if (/^\$(pbkdf2|argon2|2[aby]\$|5\$|6\$)/.test(o.ssoClientSecret)) e.ssoClientSecret = 'This is the hash for the provider; trapdoor needs the plain secret.';
      if (!re.groups.test(o.ssoGroups)) e.ssoGroups = 'One or more group names, separated by commas.';
      if (o.ssoViewerGroups && !re.groups.test(o.ssoViewerGroups)) e.ssoViewerGroups = 'Group names separated by commas, or empty.';
    }
  } else {
    if (!dialsOut(o)) {
      if (!re.ipv4.test(o.agentBind)) e.agentBind = 'An IPv4 address, or 0.0.0.0 for every address.';
      if (!port(o.agentPort)) e.agentPort = 'A port from 1 to 65535.';
      else add(+o.agentPort, 'tcp', 'agentPort');
    }
    if (dialsOut(o) || o.join) {
      if (!httpsURL(o.joinUrl, false)) e.joinUrl = 'The web UI’s address, like https://vpn-admin.example.com.';
      if (!re.token.test(o.joinToken)) e.joinToken = 'Paste the join token (tdj_…) or the web UI’s TD_JOIN_SECRET.';
      if (o.joinFingerprint && !/^sha256:[0-9a-f]{64}$/i.test(o.joinFingerprint)) e.joinFingerprint = 'The fingerprint from Nodes → This web UI’s key: sha256: and 64 digits.';
      if (!dialsOut(o) && !httpsURL(o.nodeUrl, true)) e.nodeUrl = 'How the web UI reaches this machine, like https://203.0.113.5:9443.';
      if (!o.node) e.node = 'A node that joins by itself needs a name.';
    }
  }
  return e;
}

// Line edits. Each line must be in the file exactly once.

function find(text, line) {
  const lines = text.split('\n');
  const at = lines.flatMap((l, i) => (l === line ? [i] : []));
  if (at.length !== 1) throw new Error(`compose template: expected the line ${JSON.stringify(line)} once, found it ${at.length} times`);
  return [lines, at[0]];
}

export function dropLine(text, line) {
  const [lines, i] = find(text, line);
  lines.splice(i, 1);
  return lines.join('\n');
}

export function replaceLine(text, line, by) {
  const [lines, i] = find(text, line);
  lines[i] = by;
  return lines.join('\n');
}

export function addAfter(text, line, more) {
  const [lines, i] = find(text, line);
  lines.splice(i + 1, 0, more);
  return lines.join('\n');
}

// The lines of the repository's compose files that the edits touch.
export const L = {
  tcp: '      # - "${VPN_PORT:-1194}:1194/tcp"',
  udp: '      - "${VPN_PORT:-1194}:1194/${VPN_PROTO:-udp}"',
  ovpn2Note: '      # A second OpenVPN server added in trapdoor: the same port inside and outside',
  ovpn2: '      - "${VPN2_PORT:-1195}:${VPN2_PORT:-1195}/${VPN2_PROTO:-tcp}"',
  wgNote: '      # WireGuard: the same port inside and outside; create the server with it',
  wg: '      - "${WG_PORT:-51820}:${WG_PORT:-51820}/udp"',
  awgNote: '      # AmneziaWG: the same, for the first AmneziaWG server',
  awg: '      - "${AWG_PORT:-51830}:${AWG_PORT:-51830}/udp"',
  backups: '      # - ./backups:/data/backups   # scheduled backups in a host folder (sudo chown 10001 ./backups)',
  agentNote: '      # The agent API for the web UI on the other machine (TLS). AGENT_BIND limits it',
  agentNote2: '      # to one address, e.g. this machine\'s Tailscale / WireGuard IP.',
  agent: '      - "${AGENT_BIND:-0.0.0.0}:${AGENT_PORT:-9443}:9443/tcp"',
  resolver: '      # - traefik.http.routers.trapdoor.tls.certresolver=letsencrypt',
};

function head(o, file) {
  const what = [
    o.layout === 'all' ? 'all in one' : 'a node',
    `OpenVPN ${o.ovpnProto === 'both' ? 'UDP + TCP' : o.ovpnProto.toUpperCase()} ${o.ovpnPort}`,
    o.ovpn2 && `second OpenVPN ${o.ovpn2Proto.toUpperCase()} ${o.ovpn2Port}`,
    o.wg && `WireGuard ${o.wgPort}`,
    o.awg && `AmneziaWG ${o.awgPort}`,
  ].filter(Boolean);
  return `# Made with the trapdoor configurator (${what.join(', ')}) from the repository's ${file}.\n# Your settings are in .env next to this file; the comments below are the repository's.\n`;
}

function compose(o, t) {
  const all = o.layout === 'all';
  let c = all ? t['docker-compose.yml'] : t['docker-compose.remote.yml'];
  if (o.ovpnProto === 'both') c = all ? replaceLine(c, L.tcp, L.tcp.replace('# ', '')) : addAfter(c, L.udp, '      - "${VPN_PORT:-1194}:1194/tcp"');
  else if (all) c = dropLine(dropLine(c, L.tcp), '      # Server → Protocol "UDP + TCP" (OpenVPN 2.7): publish the same port for TCP too');
  if (!o.ovpn2) c = dropLine(all ? dropLine(c, L.ovpn2Note) : c, L.ovpn2);
  if (!o.wg) c = dropLine(all ? dropLine(c, L.wgNote) : c, L.wg);
  if (!o.awg) c = dropLine(all ? dropLine(c, L.awgNote) : c, L.awg);
  if (dialsOut(o)) c = dropLine(dropLine(dropLine(c, L.agentNote), L.agentNote2), L.agent);
  if (all && o.backupFolder) c = replaceLine(c, L.backups, '      - ./backups:/data/backups # scheduled backups in a host folder (owned by uid 10001)');
  return head(o, all ? 'docker-compose.yml' : 'docker-compose.remote.yml') + c;
}

function traefik(o, t) {
  let c = t['docker-compose.traefik.yml'];
  if (o.certResolver) c = replaceLine(c, L.resolver, `      - traefik.http.routers.trapdoor.tls.certresolver=${o.certResolver}`);
  return head(o, 'docker-compose.traefik.yml') + c;
}

/** The web UI's address: as given, or from the Traefik host name. */
export const publicURL = (o) => (o.publicUrl || (o.web === 'traefik' ? `https://${o.hostname}` : '')).replace(/\/+$/, '');

// A value for .env: single quotes keep characters that compose would read ($, #, spaces).
const quote = (v) => (/^[A-Za-z0-9_.,:/@%+=~-]*$/.test(v) ? v : `'${v}'`);

function env(o, s) {
  const all = o.layout === 'all';
  const out = ['# trapdoor settings, made with the configurator. Keep this file private (chmod 600 .env): it holds secrets.',
    `# In the compose file, for opening this file in the configurator again: ovpnProto=${o.ovpnProto} backupFolder=${all && o.backupFolder} certResolver=${all && o.web === 'traefik' ? o.certResolver : ''}`,
    ''];
  const set = new Set();
  const kv = (k, v, note) => {
    set.add(k);
    if (note) out.push(`# ${note}`);
    out.push(`${k}=${v}`);
  };
  kv('TD_AGENT_TOKEN', s.agentToken, all ? 'Shared secret between the web UI and the agent' : 'The agent API’s token (sent to the web UI when the node joins)');
  if (all) kv('TD_TZ', o.tz, 'Time zone for day / month / year boundaries in traffic reports');
  kv('TD_IMAGE', o.image || `${IMAGE}:${o.tag}`);
  out.push('');
  kv('VPN_PORT', o.ovpnPort, 'OpenVPN: the port published for clients (it listens on 1194 inside)');
  kv('VPN_PROTO', o.ovpnProto === 'tcp' ? 'tcp' : 'udp');
  if (o.ovpn2) {
    kv('VPN2_PORT', o.ovpn2Port, 'A second OpenVPN server: add it in the web UI with this port and protocol');
    kv('VPN2_PROTO', o.ovpn2Proto);
  }
  if (o.wg) kv('WG_PORT', o.wgPort, 'WireGuard: create the server with this port');
  if (o.awg) kv('AWG_PORT', o.awgPort, 'AmneziaWG: create the server with this port');
  kv('VPN_NAT_SUBNET', o.nat ? o.natSubnet || 'auto' : '', o.nat ? 'NAT for VPN clients (auto: each server’s subnet)' : 'No NAT: your router has a route to the VPN subnets');
  out.push('');
  if (o.composeFiles.length || (all && o.web === 'traefik')) {
    const files = ['docker-compose.yml', ...(all && o.web === 'traefik' ? ['docker-compose.traefik.yml'] : []), ...o.composeFiles];
    kv('COMPOSE_FILE', files.join(':'), 'The compose files used together');
  }
  if (all) {
    if (o.web === 'local') {
      kv('WEB_BIND', `${o.webBind}:${o.webPort}`, 'The web UI on the host: keep it local and use an SSH tunnel or an HTTPS proxy');
    } else {
      kv('TD_HOSTNAME', o.hostname, 'Behind Traefik');
      kv('TRAEFIK_NETWORK', o.traefikNetwork);
    }
    if (publicURL(o)) kv('TD_PUBLIC_URL', publicURL(o), 'This web UI’s address: links in notifications, single sign-on');
    kv('TD_COOKIE_SECURE', o.cookieSecure);
    if (o.sso) {
      kv('TD_OIDC_ISSUER', o.ssoIssuer.replace(/\/+$/, ''), 'Single sign-on; the password login stays');
      kv('TD_OIDC_CLIENT_ID', o.ssoClientId);
      kv('TD_OIDC_CLIENT_SECRET', quote(o.ssoClientSecret));
      kv('TD_OIDC_GROUPS', o.ssoGroups.replace(/\s/g, ''), 'Groups that sign in as admins');
      if (o.ssoViewerGroups) kv('TD_OIDC_VIEWER_GROUPS', o.ssoViewerGroups.replace(/\s/g, ''), 'Groups that sign in read-only');
    }
    if (o.passphrase) kv('TD_BACKUP_PASSPHRASE', s.passphrase, 'Encrypts backups; keep a copy somewhere else than the backups');
    if (o.joinSecret) kv('TD_JOIN_SECRET', s.joinSecret, 'Nodes started with this as TD_JOIN_TOKEN join by themselves');
  } else {
    if (dialsOut(o)) {
      kv('TD_AGENT_LISTEN', '127.0.0.1:9443', 'The agent connects to the web UI by itself: no port is open for it here');
    } else {
      kv('AGENT_BIND', o.agentBind, 'The agent API for the web UI on the other machine (TLS, token)');
      kv('AGENT_PORT', o.agentPort);
    }
    if (dialsOut(o) || o.join) {
      kv('TD_JOIN_URL', o.joinUrl, dialsOut(o) ? 'The web UI it connects to' : 'Join the web UI at start');
      kv('TD_JOIN_TOKEN', o.joinToken);
      if (o.joinFingerprint) kv('TD_JOIN_FINGERPRINT', o.joinFingerprint, 'The web UI’s key: the node sends nothing to anyone without it');
      if (!dialsOut(o)) kv('TD_NODE_URL', o.nodeUrl);
    }
  }
  if (!all && o.ownFiles) kv('TD_GROUP_CUSTOM_CONFIG', 'on', 'In a server group, the main server decides which scripts, plugins and CA are used here; put those files on this machine yourself');
  if (o.scripts) kv('TD_SCRIPTS', 'on', 'Scripts can be edited in the web UI: its admins can run commands on this machine');
  if (o.machine) kv('TD_MACHINE', o.machine, 'Shown in the web UI as machine › node');
  if (o.node) kv('TD_NODE_NAME', o.node, o.machine ? '' : 'Shown in the web UI as machine › node');
  const extra = o.extra.filter(([k]) => !set.has(k));
  if (extra.length) out.push('', '# Kept from your .env', ...extra.map(([, line]) => line));
  return out.filter((l, i, a) => !(l === '' && a[i - 1] === '')).join('\n').trimEnd() + '\n';
}

/** What to run on the machine, as [comment, command] pairs; a missing command is a note. */
export function steps(o) {
  const all = o.layout === 'all';
  const files = ['docker-compose.yml', '.env', ...(all && o.web === 'traefik' ? ['docker-compose.traefik.yml'] : [])];
  const s = [
    o.update
      ? ['In trapdoor’s folder: keep a copy of the files you have', 'for f in docker-compose*.yml .env; do cp -p "$f" "$f.bak"; done']
      : ['A folder for trapdoor', 'mkdir -p trapdoor && cd trapdoor'],
    ...(o.update ? [['If you changed docker-compose.yml yourself, make the same changes in the new one']] : []),
    [`Save ${files.join(', ')} in it, then keep .env private`, 'chmod 600 .env'],
  ];
  if (all && o.backupFolder) s.push(['The folder for scheduled backups (the web UI runs as uid 10001)', 'mkdir -p backups && sudo chown 10001 backups']);
  s.push([o.update ? 'Apply (VPN clients reconnect if the VPN container is recreated)' : 'Start', 'docker compose up -d']);
  if (all && o.sso) s.push(['Register trapdoor at the sign-in provider (docs/oidc.md in the repository) with this redirect address', `${publicURL(o)}/api/v1/auth/oidc/callback`]);
  if (o.update) {
    // the admin or the node is there already
  } else if (all) {
    s.push(['The first admin (asks for a password)', 'docker compose exec -it web trapdoor user add admin']);
    if (o.web === 'traefik') s.push([`Open https://${o.hostname} and follow the setup`]);
    else if (o.webBind === '127.0.0.1') s.push([`From your computer: an SSH tunnel, then open http://127.0.0.1:${o.webPort}`, `ssh -L ${o.webPort}:127.0.0.1:${o.webPort} you@your-server`]);
    else s.push([`Open http://<this machine>:${o.webPort}, or better, put an HTTPS proxy in front`]);
  } else if (dialsOut(o)) {
    s.push(['The node connects to the web UI by itself; check Nodes there', 'docker compose logs agent | grep -i "web UI"']);
  } else if (o.join) {
    s.push(['The node joins the web UI by itself; check Nodes there', 'docker compose logs agent | grep -i join']);
  } else {
    s.push(['Add it by hand in the web UI (Nodes → Add a node → By hand) with this fingerprint and TD_AGENT_TOKEN from .env', 'docker compose exec agent trapdoor agent-cert']);
  }
  const p = ports(o);
  s.push([`Open in the firewall (and the cloud provider’s security group): ${p.map(([n, pr, w]) => `${pr.toUpperCase()} ${n} (${w})`).join(', ')}`]);
  for (const [n, pr] of p) s.push([null, `sudo ufw allow ${n}/${pr}`]);
  // No ufw command for the agent port: Docker's published ports bypass ufw.
  if (dialsOut(o)) {
    s.push(['Nothing to open for the agent: it connects to the web UI itself. Outgoing HTTPS has to work, and a login page or proxy in front of the web UI must let /api/v1/nodes/connect through']);
  } else if (!all && privateIP.test(o.agentBind)) {
    s.push([`The agent API listens only on ${o.agentBind}, TCP ${o.agentPort}: do not forward this port from the internet. The web UI’s machine must be in the same private network`]);
  } else if (!all) {
    s.push([`Agent API, TCP ${o.agentPort}: allow it only from the web UI’s machine, in the cloud provider’s firewall or your router. ufw is not enough, because ports published by Docker usually bypass it. No such firewall? Use a Tailscale or WireGuard address for “Agent API listens on” (AGENT_BIND). To check, run this on a machine that is not the web UI’s; it must not connect`, `nc -vz -w 5 <this machine's address> ${o.agentPort}`]);
  }
  if (all && o.plan !== 'one') {
    s.push(['In the web UI: set up the OpenVPN server if it is new, then get a join token in Nodes → Add a node']);
    s.push(['For the next machine: choose “Another machine” on this page and take its files']);
  }
  if (!all && o.ownFiles) {
    s.push(['Put your own files on this machine, at the same path as on the first one: the folder openvpn here is /etc/openvpn in the containers. Scripts must be executable (chmod 755), certificates and lists of blocked clients readable (chmod 644). trapdoor does not copy them; the web UI shows which are missing when you add the server to the group']);
  }
  if (!all && o.plan === 'group') {
    s.push([`When the node is in Nodes: open the Server page of the first machine’s OpenVPN server, press Make a group (the first time), then Add a server with this node, its public address and port ${o.ovpnPort}`]);
    s.push(['Give the clients their new profile: the Clients page shows who still has the old one']);
  }
  return s;
}

/**
 * Everything the page shows: { errors, files: [{ name, text }], steps }.
 * t: the compose files by name; s: secrets from newSecrets.
 */
export function render(o, t, s) {
  const errors = validate(o);
  if (Object.keys(errors).length) return { errors, files: [], steps: [] };
  const files = [
    { name: 'docker-compose.yml', text: compose(o, t) },
    { name: '.env', text: env(o, s) },
  ];
  if (o.layout === 'all' && o.web === 'traefik') files.push({ name: 'docker-compose.traefik.yml', text: traefik(o, t) });
  return { errors, files, steps: steps(o) };
}

// Opening an existing .env.

/** Lines of a .env as { name: { value, raw, line } }; the last one of a name counts, as in compose. */
export function parseEnv(text) {
  const vars = {};
  const lines = text.replace(/^\uFEFF/, '').split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const m = /^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/.exec(lines[i]);
    if (!m) continue;
    let raw = m[2];
    const q = raw[0];
    let value;
    if (q === '"' || q === "'") {
      const end = () => { // the closing quote; in "…" a backslash escapes one
        for (let j = 1; j < raw.length; j++) {
          if (q === '"' && raw[j] === '\\') j++;
          else if (raw[j] === q) return j;
        }
        return -1;
      };
      while (end() < 0 && i + 1 < lines.length) raw += '\n' + lines[++i];
      const at = end();
      if (at > 0) raw = raw.slice(0, at + 1);
      value = at > 0 ? raw.slice(1, -1) : raw;
    } else {
      raw = raw.replace(/(^|\s)#.*$/, '').trim();
      value = raw;
    }
    delete vars[m[1]]; // keeps the order of the last one
    vars[m[1]] = { value, raw, line: `${m[1]}=${raw}` };
  }
  return vars;
}

/**
 * An existing .env → { options, secrets, notes } for the form, or { error }.
 * Secrets stay as they are, settings without a field are kept (extra), and
 * notes say what to check. fresh: newSecrets() for the ones the file lacks.
 */
export function readEnv(text, fresh) {
  const vars = parseEnv(text);
  const known = ['TD_AGENT_TOKEN', 'TD_IMAGE', 'TD_TZ', 'VPN_PORT', 'OPENVPN_DIR'];
  if (!known.some((k) => k in vars)) return { error: 'This does not look like trapdoor’s .env: none of its settings are in it.' };
  const o = { ...defaults(), update: true };
  const notes = [];
  const used = new Set();
  const take = (k) => {
    used.add(k);
    return vars[k]?.value ?? '';
  };
  const has = (k) => Boolean(vars[k]?.value);
  const mark = /^# In the compose file, for opening this file in the configurator again: ovpnProto=(\S*) backupFolder=(\S*) certResolver=(\S*)\s*$/m.exec(text);
  const ours = Boolean(mark) || text.includes('# trapdoor settings, made with the configurator.');

  o.layout = ['AGENT_PORT', 'AGENT_BIND', 'TD_JOIN_URL', 'TD_NODE_URL'].some(has) ? 'node' : 'all';
  if (o.layout === 'node' || has('TD_JOIN_SECRET')) o.plan = 'many';
  const all = o.layout === 'all';
  const image = take('TD_IMAGE');
  if (image.startsWith(`${IMAGE}:`)) o.tag = image.slice(IMAGE.length + 1);
  else if (image) {
    o.image = vars.TD_IMAGE.raw;
    notes.push(`The image stays ${image}; the image tag field is not used.`);
  }
  const proto = (k, d) => {
    const v = take(k) || d;
    if (v === 'udp' || v === 'tcp') return v;
    notes.push(`${k}=${v} is not a choice here: ${d.toUpperCase()} is set instead.`);
    return d;
  };
  o.ovpnPort = take('VPN_PORT') || o.ovpnPort;
  o.ovpnProto = proto('VPN_PROTO', 'udp');
  if (mark) {
    if (mark[1] === 'both') o.ovpnProto = 'both';
    o.backupFolder = mark[2] === 'true';
    o.certResolver = mark[3];
  } else {
    notes.push(`Not in this file, so check them: OpenVPN on UDP + TCP${all ? ', the backups folder on the host, Traefik’s certificate resolver' : ''}.`);
  }
  // The repository's compose file publishes every port, with a default when .env has none.
  o.ovpn2 = has('VPN2_PORT') || !ours;
  o.ovpn2Port = take('VPN2_PORT') || 1195;
  o.ovpn2Proto = proto('VPN2_PROTO', 'tcp');
  o.wg = has('WG_PORT') || !ours;
  o.wgPort = take('WG_PORT') || o.wgPort;
  o.awg = has('AWG_PORT') || !ours;
  o.awgPort = take('AWG_PORT') || o.awgPort;
  const nat = take('VPN_NAT_SUBNET');
  o.nat = !('VPN_NAT_SUBNET' in vars) || nat !== '';
  if (nat && nat !== 'auto') o.natSubnet = nat;
  o.machine = take('TD_MACHINE');
  o.node = take('TD_NODE_NAME');
  if (['on', 'off'].includes(vars.TD_SCRIPTS?.value)) o.scripts = take('TD_SCRIPTS') === 'on';
  if (!all && ['on', 'off'].includes(vars.TD_GROUP_CUSTOM_CONFIG?.value)) o.ownFiles = take('TD_GROUP_CUSTOM_CONFIG') === 'on';
  if (o.ownFiles) o.plan = 'group';
  const files = take('COMPOSE_FILE').split(':').filter(Boolean);
  o.composeFiles = files.filter((f) => !/^(\.\/)?docker-compose(\.traefik|\.remote)?\.yml$/.test(f));
  if (o.composeFiles.length) notes.push(`Your own compose files stay in COMPOSE_FILE: ${o.composeFiles.join(', ')}.`);

  if (all) {
    o.tz = take('TD_TZ') || 'UTC';
    o.web = files.some((f) => f.includes('traefik')) || has('TD_HOSTNAME') ? 'traefik' : 'local';
    const bind = /^(?:(.*):)?(\d+)$/.exec(take('WEB_BIND'));
    if (bind) [o.webBind, o.webPort] = [bind[1] ?? '0.0.0.0', bind[2]];
    o.hostname = take('TD_HOSTNAME');
    o.traefikNetwork = take('TRAEFIK_NETWORK') || o.traefikNetwork;
    const url = take('TD_PUBLIC_URL').replace(/\/+$/, '');
    if (!(o.web === 'traefik' && url === `https://${o.hostname}`)) o.publicUrl = url;
    o.cookieSecure = take('TD_COOKIE_SECURE') !== 'false';
    o.passphrase = has('TD_BACKUP_PASSPHRASE');
    o.joinSecret = has('TD_JOIN_SECRET');
    o.sso = has('TD_OIDC_ISSUER');
    o.ssoIssuer = take('TD_OIDC_ISSUER');
    o.ssoClientId = take('TD_OIDC_CLIENT_ID') || o.ssoClientId;
    o.ssoClientSecret = take('TD_OIDC_CLIENT_SECRET');
    o.ssoGroups = take('TD_OIDC_GROUPS') || o.ssoGroups;
    o.ssoViewerGroups = take('TD_OIDC_VIEWER_GROUPS');
  } else {
    o.connect = has('TD_JOIN_URL') && !has('TD_NODE_URL') ? 'out' : 'in';
    if (o.connect === 'out' && vars.TD_AGENT_LISTEN?.value === '127.0.0.1:9443') take('TD_AGENT_LISTEN');
    o.agentBind = take('AGENT_BIND') || o.agentBind;
    o.agentPort = take('AGENT_PORT') || o.agentPort;
    o.joinUrl = take('TD_JOIN_URL');
    o.joinToken = take('TD_JOIN_TOKEN');
    o.joinFingerprint = take('TD_JOIN_FINGERPRINT');
    o.nodeUrl = take('TD_NODE_URL');
    o.join = o.connect === 'out' || o.joinUrl !== '';
  }
  // Secrets as they are written, quotes included.
  const secret = (k, d) => {
    used.add(k);
    return has(k) ? vars[k].raw : d;
  };
  const secrets = { agentToken: secret('TD_AGENT_TOKEN', fresh.agentToken), passphrase: fresh.passphrase, joinSecret: fresh.joinSecret };
  if (!has('TD_AGENT_TOKEN')) notes.push('There was no TD_AGENT_TOKEN: a new one was made.');
  if (all) {
    secrets.passphrase = secret('TD_BACKUP_PASSPHRASE', fresh.passphrase);
    secrets.joinSecret = secret('TD_JOIN_SECRET', fresh.joinSecret);
  }
  o.extra = Object.entries(vars).filter(([k, v]) => !used.has(k) && v.value !== '').map(([k, v]) => [k, v.line]);
  if (o.extra.length) notes.push(`Kept as they are, at the end of the file: ${o.extra.map(([k]) => k).join(', ')}.`);
  return { options: o, secrets, notes };
}

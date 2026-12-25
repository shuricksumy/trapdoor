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
  // node
  agentBind: '0.0.0.0',
  agentPort: 9443,
  join: true,
  joinUrl: '',
  joinToken: '',
  nodeUrl: '',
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
};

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
  } else {
    if (!re.ipv4.test(o.agentBind)) e.agentBind = 'An IPv4 address, or 0.0.0.0 for every address.';
    if (!port(o.agentPort)) e.agentPort = 'A port from 1 to 65535.';
    else add(+o.agentPort, 'tcp', 'agentPort');
    if (o.join) {
      if (!httpsURL(o.joinUrl, false)) e.joinUrl = 'The web UI’s address, like https://vpn-admin.example.com.';
      if (!re.token.test(o.joinToken)) e.joinToken = 'Paste the join token (tdj_…) or the web UI’s TD_JOIN_SECRET.';
      if (!httpsURL(o.nodeUrl, true)) e.nodeUrl = 'How the web UI reaches this machine, like https://203.0.113.5:9443.';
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
  if (all && o.backupFolder) c = replaceLine(c, L.backups, '      - ./backups:/data/backups # scheduled backups in a host folder (owned by uid 10001)');
  return head(o, all ? 'docker-compose.yml' : 'docker-compose.remote.yml') + c;
}

function traefik(o, t) {
  let c = t['docker-compose.traefik.yml'];
  if (o.certResolver) c = replaceLine(c, L.resolver, `      - traefik.http.routers.trapdoor.tls.certresolver=${o.certResolver}`);
  return head(o, 'docker-compose.traefik.yml') + c;
}

function env(o, s) {
  const all = o.layout === 'all';
  const out = ['# trapdoor settings, made with the configurator. Keep this file private (chmod 600 .env): it holds secrets.', ''];
  const kv = (k, v, note) => {
    if (note) out.push(`# ${note}`);
    out.push(`${k}=${v}`);
  };
  kv('TD_AGENT_TOKEN', s.agentToken, all ? 'Shared secret between the web UI and the agent' : 'The agent API’s token (sent to the web UI when the node joins)');
  if (all) kv('TD_TZ', o.tz, 'Time zone for day / month / year boundaries in traffic reports');
  kv('TD_IMAGE', `${IMAGE}:${o.tag}`);
  out.push('');
  kv('VPN_PORT', o.ovpnPort, 'OpenVPN: the port published for clients (it listens on 1194 inside)');
  kv('VPN_PROTO', o.ovpnProto === 'tcp' ? 'tcp' : 'udp');
  if (o.ovpn2) {
    kv('VPN2_PORT', o.ovpn2Port, 'A second OpenVPN server: add it in the web UI with this port and protocol');
    kv('VPN2_PROTO', o.ovpn2Proto);
  }
  if (o.wg) kv('WG_PORT', o.wgPort, 'WireGuard: create the server with this port');
  if (o.awg) kv('AWG_PORT', o.awgPort, 'AmneziaWG: create the server with this port');
  kv('VPN_NAT_SUBNET', o.nat ? 'auto' : '', o.nat ? 'NAT for VPN clients (auto: each server’s subnet)' : 'No NAT: your router has a route to the VPN subnets');
  out.push('');
  if (all) {
    if (o.web === 'local') {
      kv('WEB_BIND', `${o.webBind}:${o.webPort}`, 'The web UI on the host: keep it local and use an SSH tunnel or an HTTPS proxy');
    } else {
      kv('COMPOSE_FILE', 'docker-compose.yml:docker-compose.traefik.yml', 'Behind Traefik');
      kv('TD_HOSTNAME', o.hostname);
      kv('TRAEFIK_NETWORK', o.traefikNetwork);
      kv('TD_PUBLIC_URL', `https://${o.hostname}`, 'Link in notification emails');
    }
    kv('TD_COOKIE_SECURE', 'true');
    if (o.passphrase) kv('TD_BACKUP_PASSPHRASE', s.passphrase, 'Encrypts backups; keep a copy somewhere else than the backups');
    if (o.joinSecret) kv('TD_JOIN_SECRET', s.joinSecret, 'Nodes started with this as TD_JOIN_TOKEN join by themselves');
  } else {
    kv('AGENT_BIND', o.agentBind, 'The agent API for the web UI on the other machine (TLS, token)');
    kv('AGENT_PORT', o.agentPort);
    if (o.join) {
      kv('TD_JOIN_URL', o.joinUrl, 'Join the web UI at start');
      kv('TD_JOIN_TOKEN', o.joinToken);
      kv('TD_NODE_URL', o.nodeUrl);
    }
  }
  if (o.machine) kv('TD_MACHINE', o.machine, 'Shown in the web UI as machine › node');
  if (o.node) kv('TD_NODE_NAME', o.node, o.machine ? '' : 'Shown in the web UI as machine › node');
  return out.filter((l, i, a) => !(l === '' && a[i - 1] === '')).join('\n').trimEnd() + '\n';
}

/** What to run on the machine, as [comment, command] pairs; a missing command is a note. */
export function steps(o) {
  const all = o.layout === 'all';
  const files = ['docker-compose.yml', '.env', ...(all && o.web === 'traefik' ? ['docker-compose.traefik.yml'] : [])];
  const s = [
    ['A folder for trapdoor', 'mkdir -p trapdoor && cd trapdoor'],
    [`Save ${files.join(', ')} in it, then keep .env private`, 'chmod 600 .env'],
  ];
  if (all && o.backupFolder) s.push(['The folder for scheduled backups (the web UI runs as uid 10001)', 'mkdir -p backups && sudo chown 10001 backups']);
  s.push(['Start', 'docker compose up -d']);
  if (all) {
    s.push(['The first admin (asks for a password)', 'docker compose exec -it web trapdoor user add admin']);
    if (o.web === 'traefik') s.push([`Open https://${o.hostname} and follow the setup`]);
    else if (o.webBind === '127.0.0.1') s.push([`From your computer: an SSH tunnel, then open http://127.0.0.1:${o.webPort}`, `ssh -L ${o.webPort}:127.0.0.1:${o.webPort} you@your-server`]);
    else s.push([`Open http://<this machine>:${o.webPort}, or better, put an HTTPS proxy in front`]);
  } else if (o.join) {
    s.push(['The node joins the web UI by itself; check Nodes there', 'docker compose logs agent | grep -i join']);
  } else {
    s.push(['Add it by hand in the web UI (Nodes → Add a node → By hand) with this fingerprint and TD_AGENT_TOKEN from .env', 'docker compose exec agent trapdoor agent-cert']);
  }
  const p = ports(o);
  if (!all) p.unshift([+o.agentPort, 'tcp', 'agent API, only from the web UI’s machine']);
  s.push([`Open in the firewall (and the cloud provider’s security group): ${p.map(([n, pr, w]) => `${pr.toUpperCase()} ${n} (${w})`).join(', ')}`]);
  for (const [n, pr, w] of p) {
    s.push([null, w.startsWith('agent') ? `sudo ufw allow from <web UI's address> to any port ${n} proto ${pr}` : `sudo ufw allow ${n}/${pr}`]);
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

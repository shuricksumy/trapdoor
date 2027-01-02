// A server group: several OpenVPN servers with the same clients, shown as one
// server (api.Group in GET /servers and /status). Plain functions, so they
// can be tested.

import { crlAttention } from './crl.js';

/** A group with more than one server. */
export const isGroup = (s) => (s?.group?.servers?.length ?? 0) > 1;

/** Its node does not answer: nothing is known about it now. */
export const away = (m) => m.mgmt_error === 'the node does not answer';

/** One server of a group for its dot and words; the same keys as serverState(). */
export function memberState(m) {
  if (m.stopped) return { key: 'off', label: 'Stopped' };
  if (m.openvpn_version) return { key: 'ok', label: 'Running' };
  return away(m) ? { key: 'bad', label: 'Node not reachable' } : { key: 'bad', label: 'Not running' };
}

/** The whole group: clients can connect while one of its servers runs. */
export function groupState(g) {
  const on = g.servers.filter((m) => memberState(m).key === 'ok').length;
  if (on === g.servers.length) return { key: 'ok', label: 'Running' };
  if (on) return { key: 'warn', label: `${on} of ${g.servers.length} running` };
  return g.servers.every((m) => m.stopped) ? { key: 'off', label: 'Stopped' } : { key: 'bad', label: 'Not running' };
}

/**
 * The revocation lists (CRLs) of an outside CA, which the admin keeps on every
 * node: about to end, or older than the main server's for more than a day.
 */
function outsideLists(m, main, at, now) {
  const out = [];
  const lists = (m.crls ?? []).filter((c) => !c.own);
  for (const c of crlAttention(lists, now)) {
    const why = c.error ? `cannot be read: ${c.error}` : new Date(c.next_update) < now ? 'has ended' : 'ends soon';
    out.push({ tone: 'bad', text: `The list of revoked clients on ${at} (${c.path}) ${why}. Without a valid one it refuses every client.` });
  }
  for (const c of lists) {
    const theirs = main?.crls?.find((x) => !x.own && x.issuer === c.issuer && x.path === c.path);
    const newer = theirs && !c.error && new Date(theirs.this_update) > new Date(c.this_update);
    if (newer && now - new Date(theirs.this_update) > 86400000) {
      out.push({ tone: 'warn', text: `The list of revoked clients on ${at} (${c.path}) is older than the main server's: a client revoked since may still connect there.` });
    }
  }
  return out;
}

/** A server's short name in its group: its node, with the id when the node has two of them. */
export function memberName(g, id, nodeName) {
  const m = g?.servers.find((x) => x.id === id);
  if (!m) return '';
  const name = nodeName(m.host ?? '');
  const same = g.servers.filter((x) => (x.host ?? '') === (m.host ?? '')).length > 1;
  return same ? `${name} (${m.host ? id.slice(m.host.length + 1) : id})` : name;
}

const few = (names, max = 3) => (names.length > max ? `${names.slice(0, max).join(', ')} and ${names.length - max} more` : names.join(', '));

/**
 * What to know about a group, worst first: [{ tone, text }].
 * name: a server's id → its short name; label: a client → its display name.
 */
export function groupNotes(g, name, label = (c) => c, now = new Date()) {
  const out = [];
  const main = g.servers.find((m) => m.main);
  for (const m of g.servers) {
    const at = name(m.id);
    const still = (m.still_accepts ?? []).map(label);
    if (still.length) {
      out.push({ tone: 'bad', text: `${few(still)} ${still.length === 1 ? 'is' : 'are'} blocked but can still connect to ${at}, which does not answer. ${at} refuses ${still.length === 1 ? 'it' : 'them'} as soon as it is back.` });
    }
    if (away(m)) {
      out.push({ tone: 'warn', text: `${at} does not answer. Clients connected there are shown as offline, and it gets changes when it is back.` });
    } else if (!still.length && !m.main && !m.synced && m.sync_error) {
      out.push({ tone: 'warn', text: `${at} does not have the latest changes: ${m.sync_error}. It gets them as soon as it answers.` });
    }
    if (m.config_error) out.push({ tone: 'warn', text: `${at} keeps its old settings: ${m.config_error}.` });
    if (!m.main) out.push(...outsideLists(m, main, at, now));
    if (m.restart_error) out.push({ tone: 'bad', text: `${at} could not restart with the new settings: ${m.restart_error}` });
    else if (m.restart_pending) out.push({ tone: 'warn', text: `${at} has new settings; they are used after its restart.` });
  }
  return out.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === 'bad' ? -1 : 1));
}

// What a line of server.conf uses its file for.
const uses = {
  ca: 'The certificates of your CA',
  'crl-verify': 'The clients your CA has blocked (CRL)',
  plugin: 'A plugin',
  config: 'More OpenVPN settings',
  'ifconfig-pool-persist': 'Where OpenVPN writes the clients’ addresses: only the folder is needed',
  'auth-user-pass-verify': 'Checks the user name and password',
  'tls-verify': 'Checks the client’s certificate',
  'client-connect': 'Runs when a client connects',
  'client-disconnect': 'Runs when a client disconnects',
  'learn-address': 'Runs when a client gets its address',
  up: 'Runs when OpenVPN starts',
  down: 'Runs when OpenVPN stops',
};

/** A problem next to its file: "It is not executable" instead of the path again. */
function withoutPath(problem, path) {
  const s = problem.split(' ').map((w) => (w.replace(/[;,]$/, '').endsWith(path) ? 'it' : w)).join(' ');
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/**
 * GET /groups/{id}/needs for GroupNeeds.svelte: the admin's own files the main
 * server uses, and what is left to do on the node before it can follow.
 * null: an ordinary group, nothing to show.
 */
export function needsView(n) {
  if (!n || (!n.custom && !n.outside_ca && !n.problem && n.ready)) return null;
  const files = [];
  const other = [];
  for (const f of n.files) {
    if (!f.path) {
      other.push(`${f.directive}: ${f.problem}`);
      continue;
    }
    const use = uses[f.directive] ?? `For the line ${f.directive}`;
    const same = files.find((x) => x.path === f.path);
    if (same) {
      if (!same.uses.includes(use)) same.uses.push(use);
      same.problem ||= f.problem ?? '';
    } else files.push({ path: f.path, uses: [use], problem: f.problem ?? '' });
  }
  for (const f of files) {
    f.missing = / is missing on this node(,|$)/.test(f.problem);
    f.problem = withoutPath(f.problem, f.path);
  }
  return {
    files,
    other,
    filesDone: !other.length && files.every((f) => !f.problem),
    allowed: n.allowed,
    outsideCA: n.outside_ca,
    problem: n.problem ?? '',
    outdated: !!n.outdated,
    ready: n.ready,
    custom: n.custom,
    relative: files.some((f) => !f.path.startsWith('/')),
    inFolder: files.some((f) => !f.path.startsWith('/') || f.path.startsWith('/etc/openvpn/')),
  };
}

/** The main server's lines that a node leaves out, as a sentence ('' = none). */
export function leftOutText(n) {
  const names = n?.left_out ?? [];
  if (!names.length) return '';
  const list = names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names.at(-1)}` : names[0];
  return `Not copied from server.conf: ${list}. trapdoor takes care of ${names.length > 1 ? 'these' : 'this'} on each node.`;
}

/** Clients whose profile lacks a server of the group, as a sentence ('' = none). */
export function oldProfilesText(g) {
  const n = g?.old_profiles?.length ?? 0;
  if (!n || g.servers.length < 2) return '';
  return `${n === 1 ? '1 client needs' : `${n} clients need`} a new profile to use every server. Until then ${n === 1 ? 'it connects' : 'they connect'} to the servers ${n === 1 ? 'it knows' : 'they know'}.`;
}

/** The first free VPN network, as large as the main server's (at most a /16). */
export function nextSubnet(list, main) {
  const used = new Set();
  for (const s of list.flatMap((x) => [x, ...(x.group?.servers ?? [])])) {
    const m = /^10\.(\d+)\./.exec(s.subnet ?? '');
    if (m) used.add(Number(m[1]));
  }
  const bits = Math.max(16, Number((main?.subnet ?? '').split('/')[1]) || 24);
  for (let n = 8; n < 256; n++) if (!used.has(n)) return `10.${n}.0.0/${bits}`;
  return '';
}

/** The port a new server on a node gets, and the server there that waits for its setup. */
export function newMember(list, node) {
  const all = list.flatMap((s) => s.group?.servers ?? [s]).filter((s) => (s.host ?? '') === node);
  const empty = all.find((s) => s.type === 'openvpn' && !s.pki_ready && (s.id === 'openvpn' || s.id.endsWith('.openvpn')));
  if (empty) return { server: empty.id, id: '', port: 1194 };
  const ids = all.map((s) => (node ? s.id.slice(node.length + 1) : s.id));
  let i = 0;
  while (ids.includes(`ovpn${i}`)) i++;
  const taken = new Set(all.map((s) => s.listen_port));
  let port = 1195;
  while (taken.has(port)) port++;
  return { server: '', id: `ovpn${i}`, port };
}

/** "remote vpn.example.com 1194" → "vpn.example.com:1194". */
export const remoteText = (remote) => (remote ?? '').trim().split(/\s+/).slice(1, 3).join(':');

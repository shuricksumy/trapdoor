// People & places (GET /owners): whom the connections of every server belong
// to. Plain functions, so they can be tested.
import { relative } from './format.js';

export const ownerPage = (id) => `/people?id=${id}`;

export const devicePage = (id) => `/people?device=${id}`;

/** A connection's id over all servers. */
export const keyOf = (c) => `${c.server}/${c.name}`;
export const labelOf = (c) => c.label || c.name;

/** "Home · WireGuard", or just the name when it says the type already. */
export const serverText = (name, type) => (type && !name.toLowerCase().includes(type.toLowerCase()) ? `${name} · ${type}` : name);

/** Can it connect at all (not revoked, disabled, ended or gone)? */
export const usable = (c) => c.state === 'ok';
/** Can its profile be sent by email? */
export const sendable = (c) => usable(c) && !c.own_key;

/** Traffic this month of all of them, and how many are online or could be. */
export function ownerTotals(clients) {
  const t = { upload: 0, download: 0, online: 0, usable: 0, all: clients.length };
  for (const c of clients) {
    t.upload += c.upload ?? 0;
    t.download += c.download ?? 0;
    if (c.online) t.online++;
    if (c.online || usable(c)) t.usable++;
  }
  return t;
}

const latest = (clients) => clients.reduce((a, c) => (c.last_seen && (!a || new Date(c.last_seen) > new Date(a)) ? c.last_seen : a), null);

const neverOnline = { tone: 'off never', label: 'Never online' };
const away = (last, now) => (last ? { tone: 'off', label: 'Offline', detail: `Last online ${relative(last, now)}` } : { ...neverOnline, detail: '' });

/**
 * How a person or place is doing: { tone, label, detail }. Offline is
 * always grey: red is for what is blocked or gone. For a place it says how many
 * are connected. nameOf: server id → its name.
 */
export function ownerStatus({ kind, clients }, nameOf = (id) => id, now = Date.now()) {
  const on = clients.filter((c) => c.online);
  const off = clients.filter((c) => !c.online && usable(c));
  const t = ownerTotals(clients);
  const last = latest(clients);
  const seen = last ? `Last online ${relative(last, now)}` : 'Never online';
  if (!clients.length) return { tone: 'off', label: 'No connections yet', detail: '' };
  if (kind === 'place') {
    if (!on.length && clients.some((c) => c.state === 'unknown')) return { tone: 'warn', label: 'Not known', detail: 'Its server does not answer' };
    if (!t.usable) return { tone: 'off', label: 'No working connection', detail: seen };
    if (!on.length) return away(last, now);
    return { tone: on.length < t.usable ? 'warn' : 'ok', label: `${on.length} of ${t.usable} connected`, detail: off.length ? `Offline: ${off.map(labelOf).join(', ')}` : '' };
  }
  if (on.length) return { tone: 'ok', label: 'Online', detail: `With ${on.map((c) => `${labelOf(c)}, ${nameOf(c.server)}`).join('; ')}` };
  return away(last, now);
}

/**
 * How much of a device is blocked: { blocked, open, all }. open: connections
 * that still work, or whose server cannot be asked. Deleted and ended ones
 * cannot connect anyway.
 */
export function blockState(clients) {
  const isBlocked = (c) => c.state === 'off' && !c.online;
  const blocked = clients.filter(isBlocked).length;
  const open = clients.filter((c) => !isBlocked(c) && (c.online || (c.state !== 'ended' && c.state !== 'missing')));
  return { blocked, open, all: blocked + open.length };
}

/** ownerStatus of a device: also is it blocked, which it is when all its connections are. */
export function deviceStatus({ kind, clients }, nameOf = (id) => id, now = Date.now()) {
  const b = blockState(clients);
  if (!b.blocked) return ownerStatus({ kind, clients }, nameOf, now);
  if (!b.open.length) {
    const last = latest(clients);
    const tried = clients.map((c) => c.tried?.last).filter(Boolean).sort().at(-1);
    if (tried) return { tone: 'bad blocked', label: 'Blocked', detail: `Tried to connect ${relative(tried, now)}` };
    return { tone: 'bad blocked', label: 'Blocked', detail: last ? `Last online ${relative(last, now)}` : 'Never online' };
  }
  const why = (c) => (c.online ? ', online' : c.state === 'unknown' ? ', does not answer' : '');
  return { tone: 'warn', label: `Partly blocked, ${b.blocked} of ${b.all}`, detail: `Not blocked: ${b.open.map((c) => `${labelOf(c)} (${nameOf(c.server)}${why(c)})`).join('; ')}` };
}

/** The pill of one connection. */
export function connectionPill(c) {
  if (c.online) return { tone: 'ok', label: 'Online' };
  if (c.state === 'off') return { tone: 'bad blocked', label: 'Blocked', title: 'Unblock it on its own page' };
  if (c.state === 'ended') return { tone: 'bad', label: 'Ended', title: 'Past its end date' };
  if (c.state === 'missing') return { tone: 'bad', label: 'Deleted', title: 'Its server does not have this client any more' };
  if (c.state === 'unknown') return { tone: 'warn', label: 'Not known', title: 'Its server or node does not answer' };
  return c.last_seen ? { tone: 'off', label: 'Offline' } : neverOnline;
}

/** Connections that match a search (name, email, server and what it is for). */
export function findConnections(list, search, servers = []) {
  const q = search.trim().toLowerCase();
  if (!q) return list;
  const text = new Map(servers.map((s) => [s.id, `${s.name} ${s.purpose ?? ''}`]));
  return list.filter((c) => `${c.name} ${c.label ?? ''} ${c.email ?? ''} ${text.get(c.server) ?? ''}`.toLowerCase().includes(q));
}

/**
 * Unassigned connections that share an email address:
 * [{ email, owner, clients }], owner: who has that address already, or null.
 */
export function suggestions(free, owners) {
  const by = new Map();
  for (const c of free) {
    const email = c.email?.toLowerCase();
    if (!email) continue;
    if (!by.has(email)) by.set(email, { email: c.email, owner: owners.find((o) => o.email.toLowerCase() === email) ?? null, clients: [] });
    by.get(email).clients.push(c);
  }
  return [...by.values()].sort((a, b) => b.clients.length - a.clients.length || a.email.localeCompare(b.email));
}

/** "anna.k@example.com" → "Anna k", a first guess at a name. */
export function nameFromEmail(email) {
  const n = email.split('@')[0].replace(/[._+-]+/g, ' ').trim();
  return n.charAt(0).toUpperCase() + n.slice(1);
}

const has = (q, ...texts) => texts.join(' ').toLowerCase().includes(q);
const clientTexts = (clients) => clients.flatMap((c) => [c.name, c.label ?? '']);

/** People or places that match: by name, email, note, or a device or connection of theirs. */
export function findOwners(owners, devices, search) {
  const q = search.trim().toLowerCase();
  if (!q) return owners;
  return owners.filter((o) => has(q, o.name, o.email, o.note, ...devices.filter((d) => d.owner_id === o.id).map((d) => d.name), ...clientTexts(o.clients)));
}

/** Devices that match: by name, comment, owner or a connection. */
export function findDevices(devices, owners, search) {
  const q = search.trim().toLowerCase();
  if (!q) return devices;
  const names = new Map(owners.map((o) => [o.id, o.name]));
  return devices.filter((d) => has(q, d.name, d.comment, names.get(d.owner_id) ?? '', ...clientTexts(d.clients)));
}

export const ownerSorts = [
  { key: 'name', label: 'By name' },
  { key: 'attention', label: 'Offline places first' },
  { key: 'online', label: 'Online first' },
  { key: 'traffic', label: 'Most traffic first' },
];

/** In order; list: rows with name, clients and kind. */
export function sortOwners(list, sort) {
  const rank = { warn: 1, ok: 2, off: 3 };
  const attention = (o) => {
    const st = ownerStatus(o);
    const t = ownerTotals(o.clients);
    return o.kind === 'place' && t.usable && !t.online && st.tone !== 'warn' ? 0 : rank[st.tone.split(' ')[0]];
  };
  const value = {
    attention,
    online: (o) => (o.clients.some((c) => c.online) ? 0 : 1),
    traffic: (o) => { const t = ownerTotals(o.clients); return -(t.upload + t.download); },
  }[sort] ?? (() => 0);
  return [...list].sort((a, b) => value(a) - value(b) || a.name.localeCompare(b.name, undefined, { numeric: true }));
}

/**
 * Connections by node, every node and server included, also those without
 * one: [{ node, servers: [{ server, clients }], lost }]. lost: connections
 * whose server is not listed (its node does not answer).
 */
export function byNode(clients, { nodes = [], servers = [] }) {
  const known = new Set(servers.map((s) => s.id));
  const hosts = new Set(nodes.map((n) => n.host));
  const hostOf = (id) => {
    const h = id.includes('.') ? id.slice(0, id.indexOf('.')) : '';
    return hosts.has(h) ? h : '';
  };
  return nodes.map((node) => ({
    node,
    servers: servers.filter((s) => (s.host ?? '') === node.host).map((server) => ({ server, clients: clients.filter((c) => c.server === server.id) })),
    lost: clients.filter((c) => !known.has(c.server) && hostOf(c.server) === node.host),
  }));
}

/**
 * A device's connections with where each one leads, and the servers it has
 * none on: { rows: [{ c, text }], free: [{ server, text }] }. The node is
 * named when there are several. types: type → its name.
 */
export function deviceConnections(clients, page, types = {}) {
  const rows = [];
  const free = [];
  for (const g of byNode(clients, page)) {
    const on = (text) => (page.nodes.length > 1 ? `${text} on ${g.node.name}` : text);
    for (const { server, clients: list } of g.servers) {
      const text = on(serverText(server.name, types[server.type])) + (server.stopped ? ' (stopped)' : '');
      if (!list.length) free.push({ server, text });
      for (const c of list) rows.push({ c, text: server.purpose ? `${text}: ${server.purpose}` : text });
    }
    for (const c of g.lost) rows.push({ c, text: c.server });
  }
  return { rows, free };
}

/** How a group of byNode is used: { tone, label }. */
export function nodeUse(g) {
  if (g.node.error) return { tone: 'bad', label: 'Does not answer' };
  const t = ownerTotals([...g.servers.flatMap((s) => s.clients), ...g.lost]);
  if (!t.all) return { tone: 'off', label: 'Not used' };
  return { tone: t.online ? 'ok' : 'off', label: t.online ? `${t.online} online` : 'Offline' };
}

/** The last time one of them was online: "Now", "3 days ago" or "Never". */
export function lastOnline(clients, now = Date.now()) {
  if (clients.some((c) => c.online)) return 'Now';
  const last = latest(clients);
  return last ? relative(last, now) : 'Never';
}

/** Traffic of groups [{ key, label, href, clients }], the most first; share: of the largest. */
export function shares(groups) {
  const rows = groups.map(({ clients, ...g }) => {
    const t = ownerTotals(clients);
    return { ...g, bytes: t.upload + t.download };
  }).filter((r) => r.bytes > 0).sort((a, b) => b.bytes - a.bytes);
  return rows.map((r) => ({ ...r, share: r.bytes / rows[0].bytes }));
}

/** A client name made of words: "Anna", "My iPhone" → "anna-my-iphone" ('' when no letter fits). */
export const clientNameFor = (...words) =>
  words.filter(Boolean).join(' ').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40);

/** The address that opens "New client" of the selected server for a device. */
export const newClientPage = (device, owner) =>
  '/clients?' + new URLSearchParams({ new: clientNameFor(owner?.name, device.name), device: device.id, for: device.name });

/** "Anna · iPhone": whom a client belongs to and its device (GET …/owners). */
export const placeText = (ref) => [ref?.name, ref?.device?.name].filter(Boolean).join(' · ');
export const placePage = (ref) => (ref.device ? devicePage(ref.device.id) : ownerPage(ref.id));

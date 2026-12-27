// People & places (GET /owners): whom the connections of every server belong
// to. Plain functions, so they can be tested.
import { relative } from './format.js';

export const ownerPage = (id) => `/people?id=${id}`;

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

/**
 * How a person or place is doing: { tone, label, detail }. People come and go,
 * so offline is normal for them; a place should be connected. nameOf: server
 * id → its name.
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
    if (!on.length) return { tone: 'bad', label: 'Offline', detail: seen };
    return { tone: on.length < t.usable ? 'warn' : 'ok', label: `${on.length} of ${t.usable} connected`, detail: off.length ? `Offline: ${off.map(labelOf).join(', ')}` : '' };
  }
  if (on.length) return { tone: 'ok', label: 'Online', detail: `With ${on.map((c) => `${labelOf(c)}, ${nameOf(c.server)}`).join('; ')}` };
  return { tone: 'off', label: 'Offline', detail: seen };
}

/** The pill of one connection. */
export function connectionPill(c, kind = 'person') {
  if (c.online) return { tone: 'ok', label: 'Online' };
  if (c.state === 'off') return { tone: 'warn', label: 'Turned off', title: 'Revoked or disabled' };
  if (c.state === 'ended') return { tone: 'bad', label: 'Ended', title: 'Past its end date' };
  if (c.state === 'missing') return { tone: 'bad', label: 'Deleted', title: 'Its server does not have this client any more' };
  if (c.state === 'unknown') return { tone: 'warn', label: 'Not known', title: 'Its server or node does not answer' };
  return { tone: kind === 'place' || c.always_on ? 'bad' : 'off', label: 'Offline' };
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

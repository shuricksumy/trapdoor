// A client's own page (/client?name=…) and what the lists share with it.
// Plain functions, so they can be tested.
import { certState, relative } from './format.js';
import { bucketSpan, known, parts, uptimePct } from './uptime.js';

export const clientPage = (name) => `/client?name=${encodeURIComponent(name)}`;

/** The pills next to a client's name: is it online, and is something wrong with it. */
export function clientPills({ cert, peer, online, alwaysOn = false, warnDays = 30 }) {
  const out = [online ? { tone: 'ok', label: 'Online' } : { tone: alwaysOn ? 'bad' : 'off', label: 'Offline' }];
  if (peer?.disabled) out.push({ tone: 'bad blocked', label: 'Blocked' });
  else if (peer?.expired) out.push({ tone: 'bad', label: 'Ended' });
  if (cert) {
    const st = certState(cert, warnDays);
    if (st.key !== 'valid') out.push({ tone: st.tone, label: st.key === 'expired' ? 'Certificate expired' : st.key === 'expiring' ? 'Certificate ends soon' : st.label });
  }
  return out;
}

/** "udp4:203.0.113.7:4711" → "203.0.113.7", "[2001:db8::1]:51820" → "2001:db8::1". */
export function ipOf(address) {
  const a = String(address ?? '').replace(/^(udp|tcp)[a-z0-9-]*:/, '');
  const v6 = /^\[(.+)\]:\d+$/.exec(a);
  if (v6) return v6[1];
  return /^[^:]+:\d+$/.test(a) ? a.slice(0, a.lastIndexOf(':')) : a;
}

/**
 * A client's days from an uptime report by day: { days: [{ start, seconds,
 * parts }], pct }, parts as the Uptime page draws them; pct: the share of the
 * time since `since` (when the client was first seen; a new client is not to
 * blame for the days before) it was online, null when never seen.
 */
export function clientDays(report, name, now = new Date(), since = null) {
  const c = report.clients.find((x) => x.name === name);
  const days = report.starts.map((start, i) => {
    const next = report.starts[i + 1] ?? report.to;
    const span = bucketSpan(start, report.step, now, next);
    const seconds = c?.buckets[i] ?? 0;
    // Before its first connection there is nothing to tell.
    if (since && new Date(next) <= new Date(since)) return { start, seconds, parts: [{ kind: 'none', frac: 1 }] };
    return { start, seconds, parts: parts(seconds, span, report.server?.[i], known(report.tracked, next)) };
  });
  if (!c || !since) return { days, pct: null };
  const from = new Date(since) > new Date(report.from) ? since : report.from;
  return { days, pct: uptimePct(c.online_seconds, { from, to: report.to }, now) };
}

/**
 * When a client's page loads its history again. Called at every refresh
 * (10 s) with what tells its connections apart: true every `every` refreshes,
 * and for the next `after` ones when it connected or disconnected (the server
 * records every 30 s, so the first may be too early).
 */
export function historyClock(every = 6, after = 4) {
  let last = null;
  let idle = 0;
  let soon = 0;
  return (key) => {
    if (last !== null && key !== last) soon = after;
    last = key;
    if (soon > 0) soon--;
    else if (++idle < every) return false;
    idle = 0;
    return true;
  };
}

/** How a client logs in, from GET …/certs/{name}/auth. */
export function loginText(auth) {
  if (!auth) return '';
  const more = [auth.totp && 'authenticator code', auth.static_password && 'password'].filter(Boolean);
  return more.length ? `Certificate and ${more.join(', ')}` : 'Certificate only';
}

const DAY = 86400e3;

/**
 * The rows of the Clients page, the same for every VPN type. list: /certs
 * (current client certificates count) or /peers. ctx, each part optional:
 * live (GET /sessions' list), uptime (its clients, for when they were last
 * seen), month (this month's users from /stats), staticIPs, emails, notify, info (GET /client-info), owners (name → { id, kind, name, device }),
 * refused, emergency (a name → truthy function), warnDays.
 * state: 'ok', 'expiring', 'expired' or 'off' (blocked: revoked / disabled).
 */
export function clientRows(list, ctx = {}, now = Date.now()) {
  const by = (rows) => new Map((rows ?? []).map((x) => [x.name, x]));
  const live = by(ctx.live);
  const seen = by(ctx.uptime);
  const month = by(ctx.month);
  const refused = by(ctx.refused);
  const info = ctx.info ?? {};
  const warn = ctx.warnDays ?? 30;
  return (list ?? [])
    .filter((c) => !('serial' in c) || (c.current && c.kind !== 'server'))
    .map((c) => {
      const cert = 'serial' in c;
      const s = live.get(c.name);
      const until = cert ? c.not_after : c.expires_at;
      const off = cert ? c.status === 'revoked' : c.disabled;
      const ended = cert ? c.status === 'expired' : c.expired;
      const soon = until && (new Date(until) - now) / DAY < warn;
      const state = off ? 'off' : ended ? 'expired' : soon ? 'expiring' : 'ok';
      const m = month.get(c.name);
      return {
        name: c.name,
        label: c.notes || c.name,
        item: c,
        online: !!s,
        since: s?.connected_since ?? null,
        server: s?.server ?? '', // in a group: where it is connected
        lastSeen: seen.get(c.name)?.last_seen ?? null,
        address: (cert ? s?.virtual_address || ctx.staticIPs?.[c.name] : c.address) || '',
        traffic: m ? m.upload + m.download : 0,
        until: until ?? null,
        state,
        email: ctx.emails?.[c.name] ?? '',
        notify: !!ctx.notify?.[c.name],
        note: info[c.name]?.note ?? '',
        owner: ctx.owners?.[c.name] ?? null,
        alwaysOn: !!info[c.name]?.always_on,
        refused: refused.get(c.name) ?? null,
        emergency: ctx.emergency?.(c.name) ?? null,
      };
    });
}

/** The tabs over the list; which: whether a row belongs. */
export const listFilters = () => [
  { key: 'all', label: 'All', which: () => true },
  { key: 'online', label: 'Online', which: (r) => r.online },
  { key: 'offline', label: 'Offline', which: (r) => !r.online && r.state !== 'off' },
  { key: 'expiring', label: 'End soon', which: (r) => r.state === 'expiring' },
  { key: 'expired', label: 'Ended', which: (r) => r.state === 'expired' },
  { key: 'off', label: 'Blocked', which: (r) => r.state === 'off' },
];

// The columns the list sorts by. value: what is compared, null when a client
// has none (those stay last either way). down: the big ones come first.
const ipValue = (ip) => (/^\d+(\.\d+){3}$/.test(ip) ? ip.split('.').reduce((n, x) => n * 256 + Number(x), 0) : null);
export const listSorts = [
  { key: 'name', label: 'Client', phone: 'Name', value: () => 0 },
  { key: 'seen', label: 'Status', phone: 'Last online', down: true, value: (r) => (r.online ? Infinity : r.lastSeen ? new Date(r.lastSeen).getTime() : null) },
  { key: 'address', label: 'VPN address', value: (r) => ipValue(r.address) },
  { key: 'traffic', label: 'This month', phone: 'Traffic this month', down: true, value: (r) => r.traffic || null },
  { key: 'until', label: 'Valid until', value: (r) => (r.until ? new Date(r.until).getTime() : null) },
];

/** The next order after a click on a column: 'name' → '-name' → 'name'; "-" is the other way round. */
export const nextSort = (sort, key) => (sort === key ? `-${key}` : key);

/** For aria-sort and the arrow: how a column is sorted now, or null. */
export function sortedAs(sort, key) {
  if (sort.replace('-', '') !== key) return null;
  return !!listSorts.find((s) => s.key === key)?.down !== sort.startsWith('-') ? 'descending' : 'ascending';
}

/** Rows that match the search (name, display name, address, email, note, person, place or device), in order. */
export function findRows(rows, { search = '', sort = 'name' } = {}) {
  const q = search.trim().toLowerCase();
  const by = listSorts.find((s) => s.key === sort.replace('-', '')) ?? listSorts[0];
  const name = (a, b) => a.label.localeCompare(b.label, undefined, { numeric: true });
  const sign = sortedAs(sort, by.key) === 'descending' ? -1 : 1;
  return rows
    .filter((r) => !q || `${r.name} ${r.label} ${r.address} ${r.email} ${r.note} ${r.owner?.name ?? ''} ${r.owner?.device?.name ?? ''}`.toLowerCase().includes(q))
    .sort((a, b) => {
      const x = by.value(a), y = by.value(b);
      if (by.key === 'name') return sign * name(a, b);
      if (x === y) return name(a, b);
      if (x === null || y === null) return x === null ? 1 : -1;
      return x < y ? -sign : sign;
    });
}

/**
 * What a client's page says about its network: { internet, reach, behind },
 * reach (networks elsewhere it gets to through the VPN) and behind (its own
 * LAN) as [{ name, nets, via }]; name '' without one, via: the client a
 * network is behind.
 * OpenVPN: net (GET /certs/{name}/network), server (/network), named
 * (/named-networks' list). WireGuard: peer, peers and the server's defaults.
 */
export function networkOf(name, { net, server, named = [], peer, peers = [], defaults }) {
  if (peer) {
    const all = peer.allowed_ips ?? defaults?.allowed_ips ?? [];
    const every = (c) => c === '0.0.0.0/0' || c === '::/0';
    const via = (c) => peers.find((p) => p.name !== name && p.lan?.includes(c))?.name ?? '';
    return {
      internet: all.some(every),
      reach: all.filter((c) => !every(c)).map((c) => ({ name: '', nets: [c], via: via(c) })),
      behind: (peer.lan ?? []).map((c) => ({ name: '', nets: [c], via: '' })),
    };
  }
  const part = (as) =>
    (net.named ?? []).filter((u) => u.as === as).map((u) => {
      const n = named.find((x) => x.name === u.name);
      return { name: u.name, nets: n?.networks ?? [], via: as === 'route' ? (n?.via ?? '') : '' };
    });
  const lanOf = (c) => Object.entries(server?.client_lans ?? {}).find(([n, lans]) => n !== name && lans.includes(c))?.[0] ?? '';
  return {
    internet: net.full_tunnel || !!server?.pushes_full_tunnel,
    reach: [...part('route'), ...net.routes.map((c) => ({ name: '', nets: [c], via: lanOf(c) }))],
    behind: [...part('lan'), ...net.lan.map((c) => ({ name: '', nets: [c], via: '' }))],
  };
}

/** An always-on client that is offline (GET /down, or down in GET /servers), after its name. */
export const downText = (d, now = Date.now()) => `should always be online, but ${d.since ? `went offline ${relative(d.since, now)}` : 'has never connected'}`;

/** When something recent happened: no year. */
export const moment = (t) => new Date(t).toLocaleString([], { day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' });

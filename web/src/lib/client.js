// A client's own page (/client?name=…) and what the lists share with it.
// Plain functions, so they can be tested.
import { certState } from './format.js';
import { bucketSpan, known, parts, uptimePct } from './uptime.js';

export const clientPage = (name) => `/client?name=${encodeURIComponent(name)}`;

/** The pills next to a client's name: is it online, and is something wrong with it. */
export function clientPills({ cert, peer, online, warnDays = 30 }) {
  const out = [online ? { tone: 'ok', label: 'Online' } : { tone: 'off', label: 'Offline' }];
  if (peer?.disabled) out.push({ tone: 'warn', label: 'Disabled' });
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
 * seen), month (this month's users from /stats), staticIPs, emails, notify,
 * refused, emergency (a name → truthy function), warnDays.
 * state: 'ok', 'expiring', 'expired' or 'off' (revoked / disabled).
 */
export function clientRows(list, ctx = {}, now = Date.now()) {
  const by = (rows) => new Map((rows ?? []).map((x) => [x.name, x]));
  const live = by(ctx.live);
  const seen = by(ctx.uptime);
  const month = by(ctx.month);
  const refused = by(ctx.refused);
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
        lastSeen: seen.get(c.name)?.last_seen ?? null,
        address: (cert ? s?.virtual_address || ctx.staticIPs?.[c.name] : c.address) || '',
        traffic: m ? m.upload + m.download : 0,
        until: until ?? null,
        state,
        email: ctx.emails?.[c.name] ?? '',
        notify: !!ctx.notify?.[c.name],
        refused: refused.get(c.name) ?? null,
        emergency: ctx.emergency?.(c.name) ?? null,
      };
    });
}

/** The tabs over the list; which: whether a row belongs. */
export const listFilters = (offLabel = 'Revoked') => [
  { key: 'all', label: 'All', which: () => true },
  { key: 'online', label: 'Online', which: (r) => r.online },
  { key: 'offline', label: 'Offline', which: (r) => !r.online && r.state !== 'off' },
  { key: 'expiring', label: 'End soon', which: (r) => r.state === 'expiring' },
  { key: 'expired', label: 'Ended', which: (r) => r.state === 'expired' },
  { key: 'off', label: offLabel, which: (r) => r.state === 'off' },
];

export const listSorts = [
  { key: 'name', label: 'Name' },
  { key: 'seen', label: 'Last online' },
  { key: 'traffic', label: 'Traffic' },
];

/** Rows that match the search (name, display name, address, email), in order. */
export function findRows(rows, { search = '', sort = 'name' } = {}) {
  const q = search.trim().toLowerCase();
  const name = (a, b) => a.label.localeCompare(b.label, undefined, { numeric: true });
  const seen = (r) => (r.online ? Infinity : r.lastSeen ? new Date(r.lastSeen).getTime() : 0);
  const order = {
    name,
    seen: (a, b) => (seen(a) === seen(b) ? name(a, b) : seen(b) - seen(a)),
    traffic: (a, b) => b.traffic - a.traffic || name(a, b),
  };
  return rows
    .filter((r) => !q || `${r.name} ${r.label} ${r.address} ${r.email}`.toLowerCase().includes(q))
    .sort(order[sort] ?? name);
}

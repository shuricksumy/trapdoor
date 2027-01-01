// Home: every server on every node at a glance (GET /api/v1/servers), and
// what needs attention anywhere. Plain functions, so they can be tested.

import { clientPage, downText } from './client.js';
import { crlAttention } from './crl.js';
import { groupNotes, groupState, isGroup, memberName } from './group.js';
import { activeOn, refusedWhy, blockedTries, stuck, triedText, timeLeft } from './emergency.js';

const DAY = 86400000;

/** A server's state for its dot and words: ok, off (stopped), bad (not running), setup. */
export function serverState(s) {
  if (isGroup(s)) return groupState(s.group);
  if (s.stopped) return { key: 'off', label: 'Stopped' };
  if (s.type === 'openvpn') {
    if (!s.pki_ready) return { key: 'warn', label: 'Not set up' };
    return s.openvpn_version ? { key: 'ok', label: 'Running' } : { key: 'bad', label: 'Not running' };
  }
  return s.running ? { key: 'ok', label: 'Running' } : { key: 'bad', label: 'Not running' };
}

/** Numbers over all servers, now. */
export function totals(list) {
  const t = { servers: 0, running: 0, connected: 0, clients: 0 };
  for (const s of list ?? []) {
    t.servers++;
    if (serverState(s).key === 'ok') t.running++;
    if (!s.stopped || isGroup(s)) t.connected += s.connected ?? 0;
    t.clients += s.clients ?? 0;
  }
  return t;
}

/** The periods Home can show the traffic of (GET /traffic?preset=); in: for "Downloaded …". */
export const periods = [
  { key: 'today', label: 'Today', in: 'today' },
  { key: 'this_month', label: 'This month', in: 'this month' },
  { key: 'last_month', label: 'Last month', in: 'last month' },
];

/** SVG bars for traffic per hour or day: [{ x, h }], each step 1 wide, height tall at most. */
export function bars(series, height = 24) {
  const max = Math.max(0, ...(series ?? []));
  if (!max) return [];
  return series.map((n, x) => ({ x, h: n ? Math.max(1, (n / max) * height) : 0 })).filter((b) => b.h > 0);
}

/** A node whose VPN container stopped applying changes (since: its last sign of life). */
export function vpnSilentText(node, since) {
  const at = new Date(since).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
  return `Node ${node}: its VPN container has given no sign of life since ${at}. Changes made here are not applied until it runs again.`;
}

/**
 * What needs attention, worst first: [{ tone, server, text, path }]. server is
 * the id to select before following path ('' = not one server's).
 * hosts: other nodes (with error when they do not answer); own: the own node
 * ({ name, silentSince }); backups: GET /backups.
 */
export function attention(list, { hosts = [], own = null, backups = null, warnDays = 30, now = new Date() } = {}) {
  const out = [];
  const add = (tone, server, text, path) => out.push({ tone, server, text, path });
  if (own?.silentSince) add('bad', '', vpnSilentText(own.name, own.silentSince), '/nodes');
  for (const h of hosts) {
    if (h.vpn_silent_since) add('bad', '', vpnSilentText(h.name, h.vpn_silent_since), '/nodes');
    if (h.error) add('bad', '', h.connects ? `Node ${h.name} is not connected to this web UI. Its VPN servers may still be running.` : `Node ${h.name} does not answer: ${h.error}`, '/nodes');
  }
  if (backups?.last && !backups.last.ok) add('bad', '', `The last backup failed: ${backups.last.error}`, '/backups');
  for (const s of list ?? []) {
    const st = serverState(s);
    if (isGroup(s)) {
      const name = (id) => memberName(s.group, id, (h) => h || own?.name || 'main');
      for (const m of s.group.servers) {
        if (!m.stopped && !m.openvpn_version && st.key !== 'bad') add('bad', s.id, `${s.name}: the server on ${name(m.id)} is not running; its clients use the others.`, '/server');
      }
      for (const n of groupNotes(s.group, name)) add(n.tone, s.id, `${s.name}: ${n.text}`, '/server');
    }
    if (st.key === 'bad') add('bad', s.id, `${s.name} is not running${s.mgmt_error || s.error ? `: ${s.mgmt_error || s.error}` : ''}.`, '/overview');
    if (st.key === 'warn' && !isGroup(s)) add('warn', s.id, `${s.name} is not set up yet.`, '/setup');
    if (s.summary_error && st.key === 'ok') add('warn', s.id, `${s.name}: its numbers cannot be read: ${s.summary_error}`, '/overview');
    if (s.ca_not_after) {
      const days = (new Date(s.ca_not_after) - now) / DAY;
      if (days < 90) add('bad', s.id, `${s.name}: the CA ${days < 0 ? 'has expired' : `expires in ${Math.ceil(days)} days`}; every client stops working then.`, '/overview');
    }
    for (const c of crlAttention(s.crls, now)) {
      add('bad', s.id, `${s.name}: the revocation list ${c.error ? 'cannot be read' : new Date(c.next_update) < now ? 'has expired, so every client is rejected' : 'expires soon'}.`, '/overview');
    }
    if (s.server_cert_end) {
      const days = Math.ceil((new Date(s.server_cert_end) - now) / DAY);
      add(days < 14 ? 'bad' : 'warn', s.id, `${s.name}: the server certificate ${days < 0 ? 'has expired' : `expires in ${days} days`}.`, '/overview');
    }
    const em = activeOn([s], now)[0]?.e;
    if (em) {
      add('bad', s.id, `${s.name}: emergency access is on for ${em.label || em.client}, ${timeLeft(em.until, now)} left.`, clientPage(em.client));
    }
    for (const r of stuck(s.refused)) {
      if (r.name === em?.client) continue;
      add('warn', s.id, `${s.name}: ${r.label || r.name} is back but cannot connect: ${refusedWhy(r)}.`, clientPage(r.name));
    }
    for (const r of blockedTries(s.refused)) {
      if (r.name !== em?.client) add('bad', s.id, `${s.name}: ${r.label || r.name} is blocked and tried to connect ${triedText(r, now)}.`, clientPage(r.name));
    }
    const back = new Set((s.refused ?? []).map((r) => r.name)); // said above, with the reason
    for (const d of s.down ?? []) {
      if (!back.has(d.name) && d.name !== em?.client) add('bad', s.id, `${s.name}: ${d.label || d.name} ${downText(d, now)}.`, clientPage(d.name));
    }
    for (const name of s.loops ?? []) add('warn', s.id, `${s.name}: ${name} kept reconnecting in the last 24 hours.`, '/sessions');
    if (s.expiring) {
      add('warn', s.id, `${s.name}: ${s.expiring === 1 ? '1 client ends' : `${s.expiring} clients end`} within ${warnDays} days.`, s.type === 'openvpn' ? '/clients?show=expiring' : '/clients');
    }
  }
  const rank = { bad: 0, warn: 1 };
  return out.sort((a, b) => rank[a.tone] - rank[b.tone]);
}

/** Show the header's server chips (else one button with a list): few servers, wide screen. */
export const chipsFit = (count, width) => count > 1 && count <= 5 && width > 760;

/**
 * How many equal columns the nodes' cards get, so that they fill the width:
 * sizes: cards per node, side by side; max: how many fit. One column less
 * when that leaves fewer gaps.
 */
export function cardColumns(sizes, max) {
  const total = sizes.reduce((a, n) => a + n, 0);
  const most = Math.max(1, Math.min(max, total));
  const gaps = (cols) => {
    let used = 0; // columns taken, whole rows included
    for (const n of sizes) {
      const span = Math.min(n, cols);
      if ((used % cols) + span > cols) used += cols - (used % cols);
      used += Math.ceil(n / cols) * span;
    }
    return Math.ceil(used / cols) * cols - total;
  };
  return most > 2 && gaps(most - 1) < gaps(most) ? most - 1 : most;
}

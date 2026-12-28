// The world map: positions, view, dots that lie together, and words. Plain
// functions, so they can be tested. Map units are degrees of longitude; y
// grows southwards (Miller projection).

const RAD = Math.PI / 180;
const TOP = 80; // no land worth showing north and south of these
const BOTTOM = -56;

export function project(lat, lon) {
  const a = Math.max(-89, Math.min(89, lat)) * RAD;
  return { x: lon, y: (-1.25 * Math.log(Math.tan(Math.PI / 4 + 0.4 * a))) / RAD };
}
export function unproject(x, y) {
  return { lat: ((Math.atan(Math.exp((-y * RAD) / 1.25)) - Math.PI / 4) / 0.4) / RAD, lon: x };
}

const y0 = project(TOP, 0).y;
const y1 = project(BOTTOM, 0).y;
export const world = { x: -180, y: y0, w: 360, h: y1 - y0 };
/** The dots land is drawn with. */
export const grid = { x: -180, y: y0, step: 1.5, cols: 240, rows: Math.floor((y1 - y0) / 1.5) };

const inView = (v, x, y, m) => x > v.x - m && x < v.x + v.w + m && y > v.y - m && y < v.y + v.h + m;

/** The outlines ("M…l…z" per ring, in 1/scale degrees) as rings with their bounds, to draw only what is in view. */
export function rings(path, scale) {
  return path.split('z').filter(Boolean).map((d) => {
    const n = d.match(/-?\d+/g);
    let x = +n[0], y = +n[1];
    let [l, r, t, b] = [x, x, y, y];
    for (let i = 2; i < n.length; i += 2) {
      x += +n[i];
      y += +n[i + 1];
      if (x < l) l = x;
      else if (x > r) r = x;
      if (y < t) t = y;
      else if (y > b) b = y;
    }
    return { d: d + 'z', l: l / scale, r: r / scale, t: t / scale, b: b / scale };
  });
}
export const visibleRings = (list, v) => list.filter((g) => g.r > v.x && g.l < v.x + v.w && g.b > v.y && g.t < v.y + v.h).map((g) => g.d).join('');

/** The dots of the detailed map: every n-th of a finer grid, at least gap apart, only those in view. */
export const fine = { x: -180, y: y0, step: 0.5, cols: 720, rows: Math.floor((y1 - y0) / 0.5) };
export function dotsIn(bits, v, gap) {
  const every = Math.max(1, Math.ceil(gap / fine.step));
  const from = (at, start) => Math.max(0, Math.floor((at - start) / fine.step / every) * every);
  let out = '';
  for (let r = from(v.y, fine.y); r < fine.rows && fine.y + r * fine.step < v.y + v.h; r += every) {
    for (let c = from(v.x, fine.x); c < fine.cols && fine.x + c * fine.step < v.x + v.w; c += every) {
      const i = r * fine.cols + c;
      if (bits.charCodeAt(i >> 3) & (128 >> (i & 7))) out += `M${fine.x + (c + 0.5) * fine.step} ${+(fine.y + (r + 0.5) * fine.step).toFixed(2)}h0`;
    }
  }
  return out;
}

/** SVG path of the land's dots (each a line of no length, drawn with round ends). */
export function landPath(base64) {
  const bits = atob(base64);
  let out = '';
  for (let i = 0; i < grid.cols * grid.rows; i++) {
    if (bits.charCodeAt(i >> 3) & (128 >> (i & 7))) out += `M${grid.x + ((i % grid.cols) + 0.5) * grid.step} ${+(grid.y + (Math.floor(i / grid.cols) + 0.5) * grid.step).toFixed(2)}h0`;
  }
  return out;
}

const MIN_W = 12; // closest zoom, degrees across

/** A view { x, y, w, h } of this shape (width / height) kept on the map. */
export function clampView(v, aspect) {
  // The whole world must fit, whatever the shape: then there is a margin.
  const maxW = Math.max(world.w, world.h * aspect);
  const w = Math.max(MIN_W, Math.min(maxW, v.w));
  const h = w / aspect;
  const cx = v.x + v.w / 2;
  const cy = v.y + v.h / 2;
  const keep = (c, size, from, len) => (size >= len ? from + (len - size) / 2 : Math.max(from, Math.min(from + len - size, c - size / 2)));
  return { x: keep(cx, w, world.x, world.w), y: keep(cy, h, world.y, world.h), w, h };
}

export const worldView = (aspect) => clampView({ ...world, w: 1e6 }, aspect);

/** The view that shows all these positions ([{ lat, lon }]), not closer than minW. */
export function fitView(spots, aspect, minW = 50) {
  if (!spots.length) return worldView(aspect);
  const ps = spots.map((s) => project(s.lat, s.lon));
  const xs = ps.map((p) => p.x);
  const ys = ps.map((p) => p.y);
  const [l, r, t, b] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
  const w = Math.max(minW, (r - l) * 1.3, (b - t) * 1.5 * aspect);
  return clampView({ x: (l + r) / 2 - w / 2, y: (t + b) / 2 - w / aspect / 2, w, h: w / aspect }, aspect);
}

/** Zoom by a factor (< 1: closer) around a point of the map, or the middle. */
export function zoomView(v, factor, aspect, at = { x: v.x + v.w / 2, y: v.y + v.h / 2 }) {
  const w = Math.max(MIN_W, Math.min(Math.max(world.w, world.h * aspect), v.w * factor));
  const f = w / v.w;
  return clampView({ x: at.x - (at.x - v.x) * f, y: at.y - (at.y - v.y) * f, w, h: v.h * f }, aspect);
}

/** blocked: blocked, but tries to connect; ok: online; bad: offline and should not be; past: a place it was connected from; off: offline, which is normal. */
export const toneOf = (c) => (c.tried ? 'blocked' : c.online ? 'ok' : c.expected ? 'bad' : c.past ? 'past' : 'off');
const rank = { blocked: -1, bad: 0, ok: 1, past: 2, off: 3 };

/**
 * Clients on the map as dots: those closer than gap (map units) share one.
 * A dot that would cover a node moves next to it.
 * → [{ key, x, y, tone, clients, online, n }]; n: how many have the dot's colour
 */
export function clusters(clients, marks, gap) {
  const out = [];
  for (const c of clients) {
    const p = project(c.spot.lat, c.spot.lon);
    let g = out.find((o) => Math.hypot(o.x - p.x, o.y - p.y) < gap);
    if (!g) out.push((g = { ...p, clients: [] }));
    g.clients.push(c);
  }
  return out.map((g) => {
    const near = marks.find((n) => Math.hypot(n.x - g.x, n.y - g.y) < gap);
    const list = [...g.clients].sort((a, b) => rank[toneOf(a)] - rank[toneOf(b)] || titleOf(a).localeCompare(titleOf(b)));
    const tone = toneOf(list[0]);
    return {
      key: list.map((c) => `${c.server}/${c.name}`).sort()[0],
      x: near ? near.x + gap : g.x,
      y: near ? near.y + gap * 0.6 : g.y,
      tone,
      n: list.filter((c) => toneOf(c) === tone).length,
      clients: list,
      online: list.filter((c) => c.online).length,
    };
  });
}

/** Nodes on the map; those closer than gap share a mark: [{ key, x, y, nodes, hosts, down }]. */
export function nodeMarks(nodes, gap) {
  const out = [];
  for (const n of nodes) {
    if (!n.spot) continue;
    const p = project(n.spot.lat, n.spot.lon);
    let g = out.find((o) => Math.hypot(o.x - p.x, o.y - p.y) < gap);
    if (!g) out.push((g = { key: n.host, ...p, nodes: [], hosts: [], down: false }));
    g.nodes.push(n);
    g.hosts.push(n.host);
    g.down ||= !!n.error;
  }
  return out;
}

/** Lines from dots to the nodes their clients are connected to: [{ key, d, on, n }]. */
export function links(dots, marks) {
  const out = [];
  for (const to of marks) {
    for (const g of dots) {
      const here = (hosts) => hosts.some((h) => to.hosts.includes(h));
      const mine = g.clients.filter((c) => here(c.hosts ?? [c.host]));
      const online = mine.filter((c) => c.online && (!c.hosts || here(c.online_hosts ?? []))).length;
      if (online || mine.some((c) => c.expected || c.past || c.tried)) out.push({ key: `${g.key}>${to.key}`, d: arc(g, to), on: online > 0, past: !mine.some((c) => c.expected || c.tried), blocked: !online && mine.some((c) => c.tried), n: online });
    }
  }
  return out;
}

/** A curve from a to b that bends north, more the longer it is. */
export function arc(a, b) {
  const dist = Math.hypot(b.x - a.x, b.y - a.y);
  const r = (n) => +n.toFixed(2);
  return `M${r(a.x)} ${r(a.y)}Q${r((a.x + b.x) / 2)} ${r((a.y + b.y) / 2 - dist * 0.22)} ${r(b.x)} ${r(b.y)}`;
}

/** The places of GET /places as dots for the map, named like clients. */
export const placeDots = (places) => places.map((p, i) => ({ server: 'place', name: String(i), label: p.spot.place || formatCoords(p.spot), spot: p.spot, hosts: p.hosts, online: p.online, online_hosts: p.online_hosts, past: true }));

/** What GET /places could not put on the map, as a sentence. */
export function leftOut(unplaced) {
  const parts = [];
  if (unplaced.local) parts.push(`${unplaced.local} from a local network`);
  if (unplaced.unknown) parts.push(`${unplaced.unknown} from addresses that are not in the location database`);
  const n = (unplaced.local ?? 0) + (unplaced.unknown ?? 0);
  return n ? `Not on the map: ${n === 1 ? '1 connection' : `${n} connections`}${parts.length > 1 ? `, ${parts.join(' and ')}` : parts[0].slice(String(n).length)}.` : '';
}

/** What to call a client: its device, else its own name. */
export const titleOf = (c) => c.device?.name || c.label || c.name;

/** Whose it is and where: "Alice · Dublin, Ireland". */
export const subOf = (c) => [c.owner?.name, c.spot?.place].filter(Boolean).join(' · ');

/** Heading for clients that share a dot: their place, if it is one. */
export function hereText(list) {
  const places = new Set(list.map((c) => c.spot?.place || ''));
  return (places.size === 1 && [...places][0]) || (list.length === 1 ? 'Here' : `${list.length} clients near each other`);
}

/** "53.35, -6.26", also as copied from other maps ("53.35° N, 6.26° W") → { lat, lon } or null. */
export function parseCoords(text) {
  const m = /^\s*([-+]?\d+(?:\.\d+)?)\s*°?\s*([NS])?\s*(?:[,;]\s*|\s+)([-+]?\d+(?:\.\d+)?)\s*°?\s*([EW])?\s*$/i.exec(text ?? '');
  if (!m) return null;
  const sign = (n, letter, minus) => (letter?.toUpperCase() === minus ? -Math.abs(n) : n);
  const lat = sign(Number(m[1]), m[2], 'S');
  const lon = sign(Number(m[3]), m[4], 'W');
  return Math.abs(lat) <= 90 && Math.abs(lon) <= 180 ? { lat, lon } : null;
}
export const formatCoords = (s) => `${+s.lat.toFixed(4)}, ${+s.lon.toFixed(4)}`;

const reasons = {
  local: 'connected from a local network',
  unknown: 'the address is not in the location database',
  off: 'locations by IP address are off',
};
export const whyText = (c) => reasons[c.why] ?? '';

/** GET /map with only one server's clients and its node (host: '' the web UI's own). */
export const forServer = (page, id, host = '') => ({
  ...page,
  nodes: page.nodes.filter((n) => n.host === host),
  clients: page.clients.filter((c) => c.server === id),
  unplaced: page.unplaced.filter((c) => c.server === id),
});

/** Numbers for the map's corner. */
export function counts(page) {
  const all = [...page.clients, ...page.unplaced];
  return {
    online: all.filter((c) => c.online).length,
    bad: all.filter((c) => toneOf(c) === 'bad').length,
    blocked: all.filter((c) => c.tried).length,
    unplaced: page.unplaced.length,
  };
}

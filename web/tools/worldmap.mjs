// Writes src/lib/worldData.js and src/lib/worldDetail.js: the world for the
// map on Home and a detailed one for zooming in, from Natural Earth's 1:110m
// and 1:50m countries (public domain). Only needed to change the map:
//   for s in 110m 50m; do curl -O https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_${s}_admin_0_countries.geojson; done
//   node tools/worldmap.mjs ne_110m_admin_0_countries.geojson ne_50m_admin_0_countries.geojson
import { readFileSync, writeFileSync } from 'node:fs';
import { fine, grid, project, unproject } from '../src/lib/worldMap.js';

const within = (r, lon, lat) => {
  let inside = false;
  for (let i = 0, j = r.length - 1; i < r.length; j = i++) {
    const [x1, y1] = r[i], [x2, y2] = r[j];
    if (y1 > lat !== y2 > lat && lon < ((x2 - x1) * (lat - y1)) / (y2 - y1) + x1) inside = !inside;
  }
  return inside;
};

// Natural Earth draws countries by who controls them; here Crimea is part of
// Ukraine, as the UN sees it: one outline without the line between them.
function joinCrimea(rings) {
  const crimea = rings.find((r) => within(r, 34.1, 45.1));
  const ukraine = rings.find((r) => within(r, 30.5, 50.4));
  if (!crimea || !ukraine) throw new Error('Crimea or Ukraine not found');
  if (crimea === ukraine) return rings;
  const c = crimea.slice(0, -1).map(String); // the last point is the first one again
  const at = ukraine.map((p, i) => (c.includes(String(p)) ? i : -1)).filter((i) => i >= 0);
  const [from, to] = [at[0], at.at(-1)];
  const start = c.indexOf(String(ukraine[from])), end = c.indexOf(String(ukraine[to]));
  if (at.length < 2 || to - from !== at.length - 1) throw new Error('Crimea does not touch Ukraine in one line');
  const walk = (step) => {
    const out = [];
    for (let i = (start + step + c.length) % c.length; i !== end; i = (i + step + c.length) % c.length) out.push(crimea[i]);
    return out;
  };
  const coast = [walk(1), walk(-1)].find((w) => !w.some((p) => ukraine.map(String).includes(String(p))));
  const joined = [...ukraine.slice(0, from + 1), ...coast, ...ukraine.slice(to)];
  return rings.filter((r) => r !== crimea).map((r) => (r === ukraine ? joined : r));
}

function write(source, file, grid, scale) {
const countries = JSON.parse(readFileSync(source)).features.filter((f) => f.properties.ADMIN !== 'Antarctica');
const rings = joinCrimea(countries.flatMap((f) => (f.geometry.type === 'Polygon' ? [f.geometry.coordinates] : f.geometry.coordinates)).flat());
const spans = new Map(rings.map((r) => [r, [Math.min(...r.map((p) => p[1])), Math.max(...r.map((p) => p[1]))]]));

// Even-odd over every ring: borders shared by two countries do not matter,
// a point is in at most one of them.
const land = (lon, lat) => {
  for (const r of rings) {
    const [south, north] = spans.get(r);
    if (lat < south || lat > north) continue;
    if (within(r, lon, lat)) return true;
  }
  return false;
};
const bits = new Uint8Array(Math.ceil((grid.cols * grid.rows) / 8));
for (let i = 0; i < grid.cols * grid.rows; i++) {
  const { lat, lon } = unproject(grid.x + ((i % grid.cols) + 0.5) * grid.step, grid.y + (Math.floor(i / grid.cols) + 0.5) * grid.step);
  if (land(lon, lat)) bits[i >> 3] |= 128 >> (i & 7);
}

// Outlines in 1/scale degrees, relative, so they stay small.
let path = '';
for (const r of rings) {
  let [px, py] = [NaN, NaN];
  let out = '';
  for (const [lon, lat] of r) {
    const p = project(lat, lon);
    const x = Math.round(p.x * scale), y = Math.round(p.y * scale);
    if (x === px && y === py) continue;
    out += out ? `${x - px < 0 ? '' : ' '}${x - px}${y - py < 0 ? '' : ' '}${y - py}` : `M${x} ${y}l`;
    [px, py] = [x, y];
  }
  if (/l.*\d.*\d/.test(out)) path += out + 'z'; // not islands smaller than a point
}
writeFileSync(new URL(`../src/lib/${file}`, import.meta.url), `// Written by tools/worldmap.mjs from Natural Earth (public domain). Do not edit.
export const land =
  '${Buffer.from(bits).toString('base64')}';
export const borders =
  '${path}';
export const scale = ${scale}; // of the borders: units per degree
`);
}
write(process.argv[2], 'worldData.js', grid, 10);
write(process.argv[3], 'worldDetail.js', fine, 20);

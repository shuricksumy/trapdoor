// Writes src/lib/worldData.js: the world for the map on Home, from Natural
// Earth's 1:110m countries (public domain). Only needed to change the map:
//   curl -O https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_110m_admin_0_countries.geojson
//   node tools/worldmap.mjs ne_110m_admin_0_countries.geojson
import { readFileSync, writeFileSync } from 'node:fs';
import { grid, project, unproject } from '../src/lib/worldMap.js';

const countries = JSON.parse(readFileSync(process.argv[2])).features.filter((f) => f.properties.ADMIN !== 'Antarctica');
const rings = countries.flatMap((f) => (f.geometry.type === 'Polygon' ? [f.geometry.coordinates] : f.geometry.coordinates)).flat();

// Even-odd over every ring: borders shared by two countries do not matter,
// a point is in at most one of them.
const land = (lon, lat) => {
  for (const r of rings) {
    let inside = false;
    for (let i = 0, j = r.length - 1; i < r.length; j = i++) {
      const [x1, y1] = r[i], [x2, y2] = r[j];
      if (y1 > lat !== y2 > lat && lon < ((x2 - x1) * (lat - y1)) / (y2 - y1) + x1) inside = !inside;
    }
    if (inside) return true;
  }
  return false;
};
const bits = new Uint8Array(Math.ceil((grid.cols * grid.rows) / 8));
for (let i = 0; i < grid.cols * grid.rows; i++) {
  const { lat, lon } = unproject(grid.x + ((i % grid.cols) + 0.5) * grid.step, grid.y + (Math.floor(i / grid.cols) + 0.5) * grid.step);
  if (land(lon, lat)) bits[i >> 3] |= 128 >> (i & 7);
}

// Outlines in tenths of a degree, relative, so they stay small.
let path = '';
for (const r of rings) {
  let [px, py] = [NaN, NaN];
  let out = '';
  for (const [lon, lat] of r) {
    const p = project(lat, lon);
    const x = Math.round(p.x * 10), y = Math.round(p.y * 10);
    if (x === px && y === py) continue;
    out += out ? `${x - px < 0 ? '' : ' '}${x - px}${y - py < 0 ? '' : ' '}${y - py}` : `M${x} ${y}l`;
    [px, py] = [x, y];
  }
  if (/l.*\d.*\d/.test(out)) path += out + 'z'; // not islands smaller than a point
}
writeFileSync(new URL('../src/lib/worldData.js', import.meta.url), `// Written by tools/worldmap.mjs from Natural Earth (public domain). Do not edit.
export const land =
  '${Buffer.from(bits).toString('base64')}';
export const borders =
  '${path}';
`);

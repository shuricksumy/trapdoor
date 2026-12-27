import assert from 'node:assert/strict';
import { test } from 'node:test';
import { borders, land } from './worldData.js';
import { arc, clampView, clusters, counts, fitView, formatCoords, grid, hereText, landPath, links, parseCoords, project, titleOf, subOf, toneOf, unproject, whyText, world, worldView, zoomView } from './worldMap.js';

const dublin = { lat: 53.35, lon: -6.26, place: 'Dublin, Ireland' };
const kyiv = { lat: 50.45, lon: 30.52, place: 'Kyiv, Ukraine' };
const sydney = { lat: -33.87, lon: 151.21, place: 'Sydney' };
const c = (name, spot, more = {}) => ({ server: 'wg0', name, host: '', online: true, expected: false, spot, ...more });
const inside = (v, s) => {
  const p = project(s.lat, s.lon);
  return p.x > v.x && p.x < v.x + v.w && p.y > v.y && p.y < v.y + v.h;
};

test('positions go to the map and back', () => {
  for (const s of [dublin, kyiv, sydney]) {
    const p = project(s.lat, s.lon);
    const back = unproject(p.x, p.y);
    assert.ok(Math.abs(back.lat - s.lat) < 1e-9 && back.lon === s.lon);
  }
  assert.ok(project(60, 0).y < project(0, 0).y);
});

test('the land is where it should be', () => {
  const path = landPath(land);
  const near = (lat, lon) => {
    const p = project(lat, lon);
    const x = grid.x + (Math.floor((p.x - grid.x) / grid.step) + 0.5) * grid.step;
    const y = +(grid.y + (Math.floor((p.y - grid.y) / grid.step) + 0.5) * grid.step).toFixed(2);
    return path.includes(`M${x} ${y}h0`);
  };
  for (const [lat, lon] of [[50, 30], [40, -100], [-25, 135], [0, 25], [60, 100], [53, -8]]) assert.ok(near(lat, lon), `${lat}, ${lon} is land`);
  for (const [lat, lon] of [[0, -30], [30, -45], [-30, 80], [40, 180], [56, 3]]) assert.ok(!near(lat, lon), `${lat}, ${lon} is water`);
  assert.match(borders, /^(M-?\d+ -?\d+l( ?-?\d+){4,}z)+$/);
});

test('views stay on the map and show every position', () => {
  for (const aspect of [0.7, 1, 2.14, 4]) {
    const w = worldView(aspect);
    assert.ok(w.w >= world.w - 1e-9 && w.h >= world.h - 1e-9, 'the whole world');
    for (const list of [[dublin], [dublin, kyiv], [dublin, kyiv, sydney]]) {
      const v = fitView(list, aspect);
      assert.ok(Math.abs(v.w / v.h - aspect) < 1e-9);
      for (const s of list) assert.ok(inside(v, s), `${s.place} at ${aspect}`);
    }
  }
  assert.ok(fitView([dublin], 2).w === 50);
  assert.deepEqual(fitView([], 2), worldView(2));
  const v = clampView({ x: -500, y: -500, w: 60, h: 30 }, 2);
  assert.equal(v.x, world.x);
  assert.equal(v.y, world.y);
  const p = project(kyiv.lat, kyiv.lon);
  const near = zoomView(fitView([dublin, kyiv], 2), 0.5, 2, p);
  assert.ok(inside(near, kyiv));
  let z = near;
  for (let i = 0; i < 30; i++) z = zoomView(z, 0.5, 2);
  assert.equal(z.w, 12);
});

test('clients that lie together share a dot, next to a node', () => {
  assert.deepEqual([toneOf(c('a')), toneOf(c('a', null, { online: false })), toneOf(c('a', null, { online: false, expected: true }))], ['ok', 'off', 'bad']);
  const list = [c('phone', dublin), c('laptop', { ...dublin, lat: 53.4 }), c('router', kyiv, { online: false, expected: true })];
  const dots = clusters(list, [], 2);
  assert.deepEqual(dots.map((d) => [d.tone, d.online, d.clients.map((x) => x.name).join()]), [['ok', 2, 'laptop,phone'], ['bad', 0, 'router']]);
  const [moved] = clusters([c('phone', dublin)], [{ host: '', spot: dublin }], 2);
  assert.ok(Math.hypot(moved.x - dublin.lon, moved.y - project(dublin.lat, 0).y) >= 2);
  // one dot stays the same while others join it
  assert.equal(clusters(list, [], 100)[0].key, 'wg0/laptop');
});

test('lines go to the node a client is on', () => {
  const nodes = [{ host: '', spot: dublin }, { host: 'vps', spot: kyiv }, { host: 'new' }];
  const dots = clusters([c('a', sydney), c('b', sydney, { host: 'vps', online: false }), c('r', kyiv, { online: false, expected: true })], nodes, 1);
  assert.deepEqual(links(dots, nodes).map((l) => [l.key, l.on, l.n]), [['wg0/a>', true, 1], ['wg0/r>', false, 0]]);
  assert.match(arc({ x: 0, y: 0 }, { x: 10, y: 0 }), /^M0 0Q5 -2.2 10 0$/);
});

test('names', () => {
  assert.equal(titleOf(c('a', dublin, { label: "Ann's phone" })), "Ann's phone");
  assert.equal(titleOf(c('a', dublin, { label: 'x', device: { id: 1, name: 'Phone' } })), 'Phone');
  assert.equal(subOf(c('a', dublin, { owner: { name: 'Ann' } })), 'Ann · Dublin, Ireland');
  assert.equal(subOf(c('a', null)), '');
  assert.equal(hereText([c('a', dublin), c('b', dublin)]), 'Dublin, Ireland');
  assert.equal(hereText([c('a', dublin), c('b', kyiv)]), '2 clients near each other');
  assert.equal(hereText([c('a', { lat: 1, lon: 1 })]), 'Here');
  assert.match(whyText({ why: 'local' }), /local network/);
  assert.deepEqual(counts({ clients: [c('a', dublin), c('b', kyiv, { online: false, expected: true })], unplaced: [c('d')] }), { online: 2, bad: 1, unplaced: 1 });
});

test('coordinates as people paste them', () => {
  assert.deepEqual(parseCoords('53.35, -6.26'), { lat: 53.35, lon: -6.26 });
  assert.deepEqual(parseCoords(' 53.35 -6.26 '), { lat: 53.35, lon: -6.26 });
  assert.deepEqual(parseCoords('53.35° N, 6.26° W'), { lat: 53.35, lon: -6.26 });
  assert.deepEqual(parseCoords('33.87S;151.21E'), { lat: -33.87, lon: 151.21 });
  for (const bad of ['', 'Dublin', '53.35', '91, 0', '0, 181', '1,2,3']) assert.equal(parseCoords(bad), null, bad);
  assert.equal(formatCoords({ lat: 53.349805, lon: -6.26031 }), '53.3498, -6.2603');
});

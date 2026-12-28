import assert from 'node:assert/strict';
import { test } from 'node:test';
import { borders, land, scale } from './worldData.js';
import * as detail from './worldDetail.js';
import { arc, forServer, clampView, clusters, counts, fitView, dotsIn, fine, formatCoords, grid, hereText, landPath, links, nodeMarks, rings, visibleRings, parseCoords, project, titleOf, subOf, toneOf, unproject, whyText, world, worldView, zoomView, leftOut, placeDots } from './worldMap.js';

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
  for (const [lat, lon] of [[50, 30], [40, -100], [-25, 135], [0, 25], [62, 15], [53, -8]]) assert.ok(near(lat, lon), `${lat}, ${lon} is land`);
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
  const [moved] = clusters([c('phone', dublin)], nodeMarks([{ host: '', spot: dublin }], 2), 2);
  assert.ok(Math.hypot(moved.x - dublin.lon, moved.y - project(dublin.lat, 0).y) >= 2);
  // one dot stays the same while others join it
  assert.equal(clusters(list, [], 100)[0].key, 'wg0/laptop');
});

test('lines go to the node a client is on', () => {
  const nodes = [{ host: '', spot: dublin }, { host: 'vps', spot: kyiv }, { host: 'new' }];
  const marks = nodeMarks(nodes, 1);
  const dots = clusters([c('a', sydney), c('b', sydney, { host: 'vps', online: false }), c('r', kyiv, { online: false, expected: true })], marks, 1);
  assert.deepEqual(links(dots, marks).map((l) => [l.key, l.on, l.n]), [['wg0/a>', true, 1], ['wg0/r>', false, 0]]);
  assert.match(arc({ x: 0, y: 0 }, { x: 10, y: 0 }), /^M0 0Q5 -2.2 10 0$/);
});

test('nodes in one place share a mark and its lines', () => {
  const nodes = [{ host: '', name: 'main', spot: dublin }, { host: 'wg', name: 'wg', spot: dublin, error: 'x' }, { host: 'vps', name: 'vps', spot: kyiv }, { host: 'new', name: 'new' }];
  const marks = nodeMarks(nodes, 1);
  assert.deepEqual(marks.map((m) => [m.hosts, m.down]), [[['', 'wg'], true], [['vps'], false]]);
  const dots = clusters([c('a', sydney), c('b', sydney, { host: 'wg' })], marks, 1);
  assert.deepEqual(links(dots, marks).map((l) => l.n), [2]);
});

test('a dot counts the clients of its colour', () => {
  const off = { online: false };
  const n = (list) => clusters(list, [], 1).map((d) => [d.tone, d.n])[0];
  assert.deepEqual(n([c('a', dublin), c('b', dublin), c('d', dublin, off)]), ['ok', 2]);
  assert.deepEqual(n([c('a', dublin), c('b', dublin, { ...off, expected: true })]), ['bad', 1]);
  assert.deepEqual(n([c('a', dublin, off), c('b', dublin, off)]), ['off', 2]);
});

test('the detailed map: only what is in view', () => {
  const all = rings(detail.borders, detail.scale);
  assert.ok(all.length > 1000 && all.every((g) => g.l >= -181 && g.r <= 181 && g.l <= g.r && g.t <= g.b));
  assert.ok(rings(borders, scale).length > 150);
  const v = fitView([dublin], 2, 20);
  const shown = visibleRings(all, v);
  assert.ok(shown.length > 1000 && shown.length < detail.borders.length / 5);
  const bits = atob(detail.land);
  const count = (view, gap) => (dotsIn(bits, view, gap).match(/M/g) ?? []).length;
  assert.ok(count(v, 0.5) > count(v, 1) && count(v, 1) > 20);
  const p = project(53.3, -7.8); // the middle of Ireland
  const cell = (at, from) => from + (Math.floor((at - from) / fine.step) + 0.5) * fine.step;
  assert.ok(dotsIn(bits, v, 0.5).includes(`M${cell(p.x, fine.x)} ${+cell(p.y, fine.y).toFixed(2)}h0`));
  const sea = project(53.5, -5.0);
  assert.ok(!dotsIn(bits, v, 0.5).includes(`M${cell(sea.x, fine.x)} ${+cell(sea.y, fine.y).toFixed(2)}h0`));
});

test('Crimea is drawn as a part of Ukraine', () => {
  for (const [path, k] of [[borders, scale], [detail.borders, detail.scale]]) {
    const around = (lat, lon) => {
      const p = project(lat, lon);
      return path.split('z').filter((d) => {
        const n = d.match(/-?\d+/g)?.map(Number) ?? [];
        let inside = false;
        const pts = [];
        for (let i = 0, x = 0, y = 0; i < n.length; i += 2) pts.push([(x += n[i]) / k, (y += n[i + 1]) / k]);
        for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
          const [x1, y1] = pts[i], [x2, y2] = pts[j];
          if (y1 > p.y !== y2 > p.y && p.x < ((x2 - x1) * (p.y - y1)) / (y2 - y1) + x1) inside = !inside;
        }
        return inside;
      });
    };
    const kyivRing = around(50.4, 30.5);
    assert.equal(kyivRing.length, 1);
    assert.deepEqual(around(45.1, 34.1), kyivRing);
  }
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
  assert.deepEqual(counts({ clients: [c('a', dublin), c('b', kyiv, { online: false, expected: true })], unplaced: [c('d')] }), { online: 2, bad: 1, blocked: 0, unplaced: 1 });
});

test('coordinates as people paste them', () => {
  assert.deepEqual(parseCoords('53.35, -6.26'), { lat: 53.35, lon: -6.26 });
  assert.deepEqual(parseCoords(' 53.35 -6.26 '), { lat: 53.35, lon: -6.26 });
  assert.deepEqual(parseCoords('53.35° N, 6.26° W'), { lat: 53.35, lon: -6.26 });
  assert.deepEqual(parseCoords('33.87S;151.21E'), { lat: -33.87, lon: 151.21 });
  for (const bad of ['', 'Dublin', '53.35', '91, 0', '0, 181', '1,2,3']) assert.equal(parseCoords(bad), null, bad);
  assert.equal(formatCoords({ lat: 53.349805, lon: -6.26031 }), '53.3498, -6.2603');
});

test('places a client connected from', () => {
  const places = [
    { spot: dublin, hosts: ['', 'vps'], online: true, online_hosts: ['vps'] },
    { spot: kyiv, hosts: [''], online: false },
    { spot: { lat: 1, lon: 2 }, hosts: [], online: false },
  ];
  const list = placeDots(places);
  assert.deepEqual(list.map(toneOf), ['ok', 'past', 'past']);
  assert.deepEqual(list.map(titleOf), [dublin.place, kyiv.place, '1, 2']);
  const marks = nodeMarks([{ host: '', name: 'main', spot: { lat: 40, lon: -74 } }, { host: 'vps', name: 'vps', spot: { lat: 50, lon: 9 } }], 1);
  const dots = clusters(list, marks, 1);
  assert.deepEqual(dots.map((d) => [d.tone, d.n]), [['ok', 1], ['past', 1], ['past', 1]]);
  // Green only to the node it is connected to now.
  assert.deepEqual(links(dots, marks).map((l) => [l.key, l.on, l.past]), [['place/0>', false, true], ['place/1>', false, true], ['place/0>vps', true, true]]);
});

test('what is not on the map', () => {
  assert.equal(leftOut({}), '');
  assert.equal(leftOut({ local: 1 }), 'Not on the map: 1 connection from a local network.');
  assert.equal(leftOut({ local: 12 }), 'Not on the map: 12 connections from a local network.');
  assert.equal(leftOut({ local: 2, unknown: 3 }), 'Not on the map: 5 connections, 2 from a local network and 3 from addresses that are not in the location database.');
});

test("one server's part of the map", () => {
  const page = { geo: { ready: true }, nodes: [{ host: '' }, { host: 'vps' }], clients: [c('a', dublin), c('b', kyiv, { server: 'vps.wg0' })], unplaced: [c('d', null, { server: 'vps.wg0' })] };
  const own = forServer(page, 'wg0');
  assert.deepEqual([own.nodes.map((n) => n.host), own.clients.map((x) => x.name), own.unplaced.length, own.geo.ready], [[''], ['a'], 0, true]);
  const vps = forServer(page, 'vps.wg0', 'vps');
  assert.deepEqual([vps.nodes.map((n) => n.host), vps.clients.map((x) => x.name), vps.unplaced.length], [['vps'], ['b'], 1]);
});

test('a blocked device that tries to connect stands out', () => {
  const tried = { ip: '203.0.113.5', count: 2, last: '2026-12-28T10:00:00Z' };
  const thief = c('phone', kyiv, { online: false, tried });
  assert.equal(toneOf(thief), 'blocked');
  const marks = nodeMarks([{ host: '', name: 'main', spot: dublin }], 1);
  const dots = clusters([c('a', kyiv), thief], marks, 1);
  assert.deepEqual([dots.length, dots[0].tone, dots[0].n], [1, 'blocked', 1]);
  assert.deepEqual(links(clusters([thief], marks, 1), marks).map((l) => [l.on, l.past, l.blocked]), [[false, false, true]]);
  assert.equal(counts({ clients: [thief], unplaced: [] }).blocked, 1);
});

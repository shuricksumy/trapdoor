import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readdirSync } from 'node:fs';
import { pages, moved, pageAt, serverMenu, topMenu, isMarked } from './pages.js';

const file = (p) => /import\('(.+?)'\)/.exec(p.load.toString())[1];
const base = { wg: false, readOnly: false, multi: false };

test('every page has its file, and every file its page', () => {
  for (const p of pages) assert.ok(existsSync(new URL(file(p), import.meta.url)), p.path);
  const listed = pages.map((p) => file(p).split('/').pop());
  assert.deepEqual(readdirSync(new URL('../pages', import.meta.url)).filter((f) => f !== 'Login.svelte' && !listed.includes(f)), []);
  for (const to of Object.values(moved)) assert.ok(pages.some((p) => p.path === to), to);
});

test('one page per address and kind of server; menu entries have an icon', () => {
  for (const wg of [false, true]) {
    const paths = pages.filter((p) => p.type !== (wg ? 'openvpn' : 'wg')).map((p) => p.path);
    assert.equal(new Set(paths).size, paths.length);
  }
  for (const p of pages.filter((x) => x.menu)) assert.ok(p.icon && !p.free, p.path);
});

test('the page at an address', () => {
  const at = (path, o) => file(pageAt(path, { ...base, ...o })).split('/').pop();
  assert.equal(at('/'), 'Dashboard.svelte');
  assert.equal(at('/', { multi: true }), 'Home.svelte');
  assert.equal(at('/', { wg: true }), 'WireGuardOverview.svelte');
  assert.equal(at('/clients', { wg: true }), 'WireGuardClients.svelte');
  assert.equal(at('/certificates'), 'Certificates.svelte');
  assert.equal(at('/hosts'), 'Nodes.svelte');
  assert.equal(at('/setup', { wg: true }), 'WireGuardOverview.svelte');
  assert.equal(at('/tools', { readOnly: true }), 'Dashboard.svelte');
  assert.equal(at('/nothing'), 'Dashboard.svelte');
});

test('the menus', () => {
  const names = (l) => l.map((p) => p.label);
  const all = ['Overview', 'Clients', 'Connected', 'Uptime', 'Traffic', 'Limits', 'Network', 'Access', 'Tools', 'Server'];
  assert.deepEqual(names(serverMenu(base)), all);
  assert.deepEqual(names(serverMenu({ ...base, wg: true })), all);
  assert.deepEqual(names(serverMenu({ ...base, readOnly: true })), all.filter((n) => n !== 'Tools'));
  assert.deepEqual(names(topMenu(true)), ['Home', 'People & places']);
  assert.deepEqual(names(topMenu(false)), ['People & places']);
  const [, cl] = serverMenu(base);
  assert.ok(isMarked(cl, cl) && isMarked(cl, pageAt('/client', base)) && !isMarked(cl, pageAt('/sessions', base)));
});

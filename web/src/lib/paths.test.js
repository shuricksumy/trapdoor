import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { isHostPath } from './paths.js';

const web = new URL('../../../internal/web/', import.meta.url);

// A path in the wrong group gives a 404 in the browser: compare with the
// routes the web server has.
test('host paths are the routes without a server', { skip: !existsSync(web) }, () => {
  const routes = readdirSync(web).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .flatMap((f) => [...readFileSync(new URL(f, web), 'utf8').matchAll(/"[A-Z]+ \/api\/v1(\/[^"]+)"/g)].map((m) => m[1]));
  assert.ok(routes.length > 100, `${routes.length} routes found`);
  const wrong = routes.filter((r) => {
    const own = /^\/servers\/\{server\}(\/.+)$/.exec(r)?.[1];
    // These two exist for both; the UI uses the short form for all servers.
    return own ? isHostPath(own) && !['/owners', '/backup'].includes(own) : !isHostPath(r);
  });
  assert.deepEqual([...new Set(wrong)], []);
});

test('only whole parts of a path count', () => {
  for (const p of ['/servers', '/servers/wg0/start', '/audit?limit=5', '/audit.csv?q=x', '/history/retention', '/places?days=30', '/email/test']) assert.ok(isHostPath(p), p);
  for (const p of ['/emails/bob', '/history/sessions', '/server/config', '/client-info/x', '/traffics', '/certs']) assert.ok(!isHostPath(p), p);
});

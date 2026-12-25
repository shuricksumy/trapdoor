// Renders every preset into <out>/<preset>/ for `docker compose config` in CI.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { render } from './configure.js';
import { presets, templates, secrets } from './presets.mjs';

const out = process.argv[2];
if (!out) throw new Error('usage: node check.mjs <out>');
for (const [name, o] of Object.entries(presets)) {
  const r = render(o, templates, secrets);
  if (Object.keys(r.errors).length) throw new Error(`${name}: ${JSON.stringify(r.errors)}`);
  mkdirSync(join(out, name), { recursive: true });
  for (const f of r.files) writeFileSync(join(out, name, f.name), f.text);
  console.log(name, r.files.map((f) => f.name).join(' '));
}

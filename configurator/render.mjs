// Writes the files for one set of options, as the page would: used by
// test/docker/smoke.sh to start trapdoor from them.
//
//   node configurator/render.mjs <out> '{"wg":true,"wgPort":51820}'
//
// Options as in configure.js defaults(). TD_AGENT_TOKEN in the environment keeps that token.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { webcrypto } from 'node:crypto';
import { defaults, newSecrets, render } from './configure.js';
import { templates } from './presets.mjs';

const [out, json = '{}'] = process.argv.slice(2);
if (!out) throw new Error('usage: node render.mjs <out> [options as JSON]');
const given = JSON.parse(json);
const unknown = Object.keys(given).filter((k) => !(k in defaults()));
if (unknown.length) throw new Error(`unknown options: ${unknown.join(', ')}`);
const secrets = newSecrets((b) => webcrypto.getRandomValues(b));
if (process.env.TD_AGENT_TOKEN) secrets.agentToken = process.env.TD_AGENT_TOKEN;
const r = render({ ...defaults(), ...given }, templates, secrets);
if (Object.keys(r.errors).length) throw new Error(JSON.stringify(r.errors));
mkdirSync(out, { recursive: true });
for (const f of r.files) writeFileSync(join(out, f.name), f.text, { mode: 0o600 });

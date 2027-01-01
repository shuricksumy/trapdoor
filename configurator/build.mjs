// Builds the configurator into <out>/ (GitHub Pages): index.html, style.css, diagrams/,
// templates.js (the repository's compose files) and app.js (configure.js +
// page.js as one classic script, so the page also works opened from disk).
//
//   node configurator/build.mjs _site [label]
import { mkdirSync, readFileSync, writeFileSync, copyFileSync, cpSync } from 'node:fs';
import { join } from 'node:path';
import { templates } from './presets.mjs';

const [out, label = ''] = process.argv.slice(2);
if (!out) throw new Error('usage: node configurator/build.mjs <out> [label]');
const here = (f) => new URL(f, import.meta.url);
mkdirSync(out, { recursive: true });

const lib = readFileSync(here('configure.js'), 'utf8').replace(/^export /gm, '');
if (/^\s*(import|export)\b/m.test(lib)) throw new Error('configure.js must not import or export anything else');
writeFileSync(join(out, 'app.js'), `'use strict';\n${lib}\n${readFileSync(here('page.js'), 'utf8')}`);
writeFileSync(
  join(out, 'templates.js'),
  `// The repository's compose files${label ? ` (${label})` : ''}.\nvar TD_TEMPLATES = ${JSON.stringify(templates, null, 1)};\nvar TD_BUILT = ${JSON.stringify(label ? `Built from ${label}.` : '')};\n`,
);
for (const f of ['index.html', 'style.css']) copyFileSync(here(f), join(out, f));
cpSync(here('diagrams'), join(out, 'diagrams'), { recursive: true });
console.log(`configurator → ${out}`);

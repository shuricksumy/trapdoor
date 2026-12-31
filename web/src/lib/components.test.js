import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { compile } from 'svelte/compiler';
import { parse } from 'acorn'; // Svelte's own parser for JavaScript

// svelte-check says nothing about a name that is not defined anywhere (e.g. a
// value left behind when a component is split); the page then stays empty.
const browser = ['document', 'window', 'location', 'localStorage', 'getSelection', 'confirm'];
const known = new Set([...Object.getOwnPropertyNames(globalThis), ...browser, 'arguments']);

/** Names a module uses but never declares or imports (scopes are not told apart). */
function undefinedNames(code) {
  const declared = new Set();
  const used = new Set();
  const declare = (n) => {
    if (n?.type === 'Identifier') declared.add(n.name);
    else if (n?.type === 'ObjectPattern') n.properties.forEach((p) => declare(p.value ?? p.argument));
    else if (n?.type === 'ArrayPattern') n.elements.forEach(declare);
    else if (n?.type === 'AssignmentPattern') declare(n.left);
    else if (n?.type === 'RestElement') declare(n.argument);
  };
  const walk = (n, key, parent) => {
    if (!n || typeof n !== 'object') return;
    if (Array.isArray(n)) return n.forEach((x) => walk(x, key, parent));
    if (n.type === 'Identifier') {
      const member = (parent.type === 'MemberExpression' && key === 'property') || (parent.type === 'Property' && key === 'key');
      if (!(member && !parent.computed) && key !== 'label') used.add(n.name);
      return;
    }
    if (n.type === 'VariableDeclarator') declare(n.id);
    if (n.type === 'CatchClause') declare(n.param);
    if (/^Import.*Specifier$/.test(n.type)) declare(n.local);
    if (/Function|Class/.test(n.type)) [n.id, ...(n.params ?? [])].forEach(declare);
    for (const [k, v] of Object.entries(n)) if (k !== 'type') walk(v, k, n);
  };
  walk(parse(code, { ecmaVersion: 'latest', sourceType: 'module' }).body, '', {});
  return [...used].filter((x) => !declared.has(x) && !known.has(x));
}

test('no component uses a name that is not defined', () => {
  assert.deepEqual(undefinedNames('const a = 1; a.b; ({ c: a }); nowhere(a);'), ['nowhere']);
  const files = readdirSync(new URL('..', import.meta.url), { recursive: true }).filter((f) => f.endsWith('.svelte'));
  assert.ok(files.length > 50);
  for (const f of files) {
    const src = readFileSync(new URL('../' + f, import.meta.url), 'utf8');
    assert.deepEqual(undefinedNames(compile(src, { filename: f }).js.code), [], f);
  }
});

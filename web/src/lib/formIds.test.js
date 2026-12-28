import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';

// A button outside its form submits the first form with that id. A dialog that
// is on a page twice then submits the hidden, empty copy, and Save does nothing.
test('dialogs that can be on a page twice have no fixed form id', () => {
  const dir = new URL('./', import.meta.url);
  for (const f of readdirSync(dir).filter((x) => x.endsWith('.svelte'))) {
    const s = readFileSync(new URL(f, dir), 'utf8');
    assert.doesNotMatch(s, /<form\b[^>]*\sid="/, `${f}: use id={formId} with $props.id()`);
    assert.doesNotMatch(s, /\sform="/, `${f}: use form={formId}`);
  }
});

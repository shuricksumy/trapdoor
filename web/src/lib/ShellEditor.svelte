<script>
  // A small shell editor: a textarea over the same text in colours.
  import { tick } from 'svelte';
  import { highlight, insertAt } from './clientScripts.js';

  let { value = $bindable(''), readonly = false, badLine = 0, label = 'Script' } = $props();
  let area = $state();
  let top = $state(0);
  let left = $state(0);
  let leave = $state(false); // Esc was pressed: Tab moves on
  const lines = $derived(value.split('\n').length);
  const parts = $derived(highlight(value));

  /** Put text at the cursor. */
  export function insert(text) {
    if (readonly || !area) return;
    const r = insertAt(value, area.selectionStart, area.selectionEnd, text);
    value = r.value;
    tick().then(() => {
      area.focus();
      area.setSelectionRange(r.at, r.at);
    });
  }

  function key(e) {
    if (e.key === 'Escape') leave = true;
    else if (e.key === 'Tab' && !e.shiftKey && !leave && !readonly) {
      e.preventDefault();
      insert('  ');
    } else if (e.key !== 'Shift') leave = false;
  }
</script>

<div class="editor" class:readonly>
  <div class="gutter" aria-hidden="true"><div style:transform="translateY({-top}px)">{#each { length: lines } as _, i (i)}<span class:bad={badLine === i + 1}>{i + 1}</span>{/each}</div></div>
  <div class="code">
    <pre aria-hidden="true" style:transform="translate({-left}px, {-top}px)">{#each parts as p, i (i)}{#if p.kind}<span class={p.kind}>{p.text}</span>{:else}{p.text}{/if}{/each}{'\n'}</pre>
    <textarea bind:this={area} bind:value {readonly} aria-label={label} spellcheck="false" autocomplete="off" autocapitalize="off" wrap="off"
      onkeydown={key} onfocus={() => (leave = false)} onscroll={(e) => ((top = e.currentTarget.scrollTop), (left = e.currentTarget.scrollLeft))}></textarea>
  </div>
</div>

<style>
  .editor { display: grid; grid-template-columns: auto minmax(0, 1fr); height: clamp(320px, 52vh, 620px); border: 1px solid var(--line); border-radius: var(--radius-m); background: var(--sunken); overflow: hidden; }
  .editor:focus-within { border-color: var(--focus); box-shadow: 0 0 0 1px var(--focus); }
  .gutter, pre, textarea { font-family: var(--mono); font-size: 13.5px; line-height: 21px; letter-spacing: 0; tab-size: 4; }
  .gutter { overflow: hidden; padding: 12px 0; min-width: 44px; text-align: right; color: var(--ink-3); border-right: 1px solid var(--line); user-select: none; }
  .gutter span { display: block; padding: 0 10px 0 8px; }
  .gutter .bad { background: var(--bad); color: var(--surface); }
  .code { position: relative; overflow: hidden; background: var(--surface); }
  .readonly .code { background: var(--sunken); }
  pre, textarea { margin: 0; padding: 12px 14px; white-space: pre; }
  pre { position: absolute; top: 0; left: 0; min-width: 100%; pointer-events: none; color: var(--ink); }
  textarea { position: absolute; inset: 0; width: 100%; height: 100%; border: 0; outline: 0; resize: none; overflow: auto; background: none; color: transparent; caret-color: var(--ink); }
  textarea::selection { background: color-mix(in srgb, var(--accent) 30%, transparent); }
  .comment { color: var(--ink-3); }
  .string { color: var(--ok); }
  .var { color: var(--accent); }
  .word { color: var(--warn); }
  @media (max-width: 640px) {
    /* 16px: an iPhone zooms in on smaller fields */
    .gutter, pre, textarea { font-size: 16px; line-height: 24px; }
    .gutter { min-width: 36px; }
    .gutter span { padding: 0 6px; }
  }
</style>

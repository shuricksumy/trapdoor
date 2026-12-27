<script>
  // One connection: its name, is it online, this month's traffic.
  import { bytes, dateTime, relative } from './format.js';
  import { selectServer } from './state.svelte.js';
  import { clientPage } from './client.js';
  import { connectionPill, labelOf } from './owners.js';

  let { c, kind = 'person', sub = '', children } = $props();
  const p = $derived(connectionPill(c, kind));
</script>

<div class="line">
  <div class="what">
    <span>{#if c.state === 'missing' || c.state === 'unknown'}<strong>{labelOf(c)}</strong>{:else}<a class="client-link" href={clientPage(c.name)} onclick={() => selectServer(c.server)}><strong>{labelOf(c)}</strong></a>{/if}{#if c.always_on}<span class="tag">Always on</span>{/if}</span>
    {#if sub}<span class="small muted">{sub}</span>{/if}
  </div>
  <div class="state">
    <span class="pill {p.tone}" title={p.title}>{p.label}</span>
    <span class="faint small" title={c.online ? dateTime(c.since) : c.last_seen ? dateTime(c.last_seen) : undefined}>{#if c.online}since {relative(c.since)}{:else if c.last_seen}{relative(c.last_seen)}{:else}never online{/if}</span>
  </div>
  <span class="use small muted" title="Traffic this month">{bytes(c.upload + c.download)}</span>
  <div class="do admin-only">{@render children?.()}</div>
</div>

<style>
  .line { display: grid; grid-template-columns: minmax(0, 1.7fr) minmax(0, 1.2fr) 76px auto; align-items: center; gap: var(--space-2) var(--space-3); min-width: 0; }
  .what { display: grid; min-width: 0; overflow-wrap: anywhere; }
  strong { font-weight: 500; }
  .tag { margin-left: 6px; padding: 0 6px; border: 1px solid var(--line); border-radius: 5px; color: var(--ink-2); font-size: 11px; white-space: nowrap; }
  .state { display: flex; flex-wrap: wrap; align-items: center; gap: 2px var(--space-2); }
  .use { text-align: right; }
  .do { display: flex; gap: var(--space-2); justify-content: flex-end; }
  .do :global(.btn.ghost:not(:hover, :focus-visible)) { color: var(--ink-3); font-weight: 400; }
  @media (max-width: 760px) {
    .line { grid-template-columns: minmax(0, 1fr) auto; }
    .state { grid-column: 1; }
    .use { grid-column: 2; grid-row: 2; text-align: right; }
    .do { grid-column: 2; grid-row: 1; }
  }
</style>

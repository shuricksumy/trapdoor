<script>
  // A list of connections of every server to tick. disabled(c): why one
  // cannot be chosen, or ''.
  import { findConnections, keyOf, labelOf, serverText } from './owners.js';
  import { paginate, savedSize } from './pager.js';
  import Pager from './Pager.svelte';
  import { typeNames } from './location.js';

  let { list, servers = [], chosen = $bindable(new Set()), disabled = () => '', searchable = true, paged = false, ownerOf = () => '' } = $props();
  let search = $state('');
  let at = $state(1);
  let size = $state(savedSize());
  $effect(() => {
    void search;
    at = 1;
  });
  const by = $derived(new Map(servers.map((s) => [s.id, s])));
  const found = $derived(findConnections(list, search, servers));
  const shown = $derived(paginate(found, at, paged ? size : Math.max(1, found.length)));
  const free = $derived(found.filter((c) => !disabled(c)));
  const all = $derived(free.length > 0 && free.every((c) => chosen.has(keyOf(c))));
  function toggle(k) {
    const s = new Set(chosen);
    if (!s.delete(k)) s.add(k);
    chosen = s;
  }
  function toggleAll() {
    const s = new Set(chosen);
    for (const c of free) all ? s.delete(keyOf(c)) : s.add(keyOf(c));
    chosen = s;
  }
</script>

<div class="picker">
  {#if searchable}<input type="search" placeholder="Name, email or server" aria-label="Search connections" bind:value={search} />{/if}
  {#if found.length > 1}<label class="check small muted"><input type="checkbox" checked={all} disabled={!free.length} onchange={toggleAll} /> All {search ? 'found' : ''} ({free.length})</label>{/if}
  <ul class={{ paged }}>
    {#each shown.rows as c (keyOf(c))}
      {@const s = by.get(c.server)}
      {@const why = disabled(c)}
      <li>
        <label class:dim={why}>
          <input type="checkbox" checked={chosen.has(keyOf(c))} disabled={!!why} onchange={() => toggle(keyOf(c))} />
          <span class="what">
            <strong>{labelOf(c)}</strong>{#if c.label}{' '}<span class="mono faint small">{c.name}</span>{/if}
            <small>{serverText(s?.name ?? c.server, typeNames[s?.type])}{#if s?.purpose}{' '}· {s.purpose}{/if}{#if c.email}{' '}· {c.email}{/if}</small>
            {#if why || ownerOf(c)}<small class="why">{why || ownerOf(c)}</small>{/if}
          </span>
        </label>
      </li>
    {:else}<li class="muted small none">No connections found.</li>{/each}
  </ul>
  {#if paged}<Pager bind:page={at} bind:size info={shown} label="Pages of connections" />{/if}
</div>

<style>
  .picker { display: grid; gap: var(--space-2); min-width: 0; }
  ul { list-style: none; margin: 0; padding: 0; max-height: 44vh; overflow-y: auto; border: 1px solid var(--line); border-radius: var(--radius-s); }
  ul.paged { max-height: none; }
  li + li { border-top: 1px solid var(--line); }
  li label { display: flex; align-items: flex-start; gap: var(--space-3); padding: var(--space-2) var(--space-3); cursor: pointer; }
  li label:hover { background: var(--sunken); }
  li input { height: auto; margin-top: 5px; }
  .check input { height: auto; }
  .what { min-width: 0; overflow-wrap: anywhere; }
  .what strong { font-weight: 500; }
  small { display: block; color: var(--ink-2); font-size: var(--step--1); }
  .why { color: var(--warn); }
  .dim { opacity: 0.6; cursor: default; }
  .none { padding: var(--space-3); }
</style>

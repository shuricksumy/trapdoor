<script>
  // Pick one of many, with a search: items [{ value, label, sub, group }].
  let { items, value = $bindable(''), placeholder = 'Search', label = 'Choose' } = $props();
  const id = $props.id();
  let search = $state('');
  const q = $derived(search.trim().toLowerCase());
  const found = $derived(items.filter((x) => !q || x.value === value || `${x.label} ${x.sub ?? ''}`.toLowerCase().includes(q)));
</script>

<div class="picker" role="radiogroup" aria-label={label}>
  {#if items.length > 8}<input type="search" {placeholder} aria-label="Search" bind:value={search} />{/if}
  <ul>
    {#each found as x, i (x.value)}
      {#if x.group && x.group !== found[i - 1]?.group}<li class="group">{x.group}</li>{/if}
      <li>
        <label class={{ on: x.value === value }}>
          <input type="radio" name={id} value={x.value} bind:group={value} />
          <span><strong>{x.label}</strong>{#if x.sub}<small>{x.sub}</small>{/if}</span>
        </label>
      </li>
    {:else}<li class="none small muted">Nothing found.</li>{/each}
  </ul>
</div>

<style>
  .picker { display: grid; gap: var(--space-2); min-width: 0; }
  ul { list-style: none; margin: 0; padding: 0; max-height: 34vh; overflow-y: auto; border: 1px solid var(--line); border-radius: var(--radius-s); }
  .group { padding: var(--space-2) var(--space-3) 2px; color: var(--ink-3); font-size: 12px; font-weight: 600; }
  label { display: flex; align-items: flex-start; gap: var(--space-3); padding: 6px var(--space-3); cursor: pointer; }
  label:hover { background: var(--sunken); }
  label.on { background: var(--accent-soft); }
  label input { height: auto; margin-top: 5px; }
  label span { min-width: 0; overflow-wrap: anywhere; }
  strong { font-weight: 500; }
  small { display: block; color: var(--ink-2); font-size: var(--step--1); }
  .none { padding: var(--space-3); }
</style>

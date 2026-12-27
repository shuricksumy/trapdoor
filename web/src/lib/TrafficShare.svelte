<script>
  // Who used how much this month, as bars: rows [{ key, label, href, bytes, share }] (see shares).
  import { bytes } from './format.js';
  let { rows } = $props();
</script>

<section class="panel">
  <div class="panel-head"><h2>Traffic this month</h2></div>
  <ul>
    {#each rows as r (r.key)}
      <li>
        <span class="name">{#if r.href}<a class="client-link" href={r.href}>{r.label}</a>{:else}{r.label}{/if}</span><span class="small muted">{bytes(r.bytes)}</span>
        <i aria-hidden="true"><b style="width: {r.share * 100}%"></b></i>
      </li>
    {/each}
  </ul>
</section>

<style>
  ul { list-style: none; margin: 0; padding: var(--space-3) var(--space-5) var(--space-5); display: grid; gap: var(--space-3); }
  li { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: baseline; gap: 4px var(--space-3); }
  .name { overflow-wrap: anywhere; }
  i { grid-column: 1 / -1; height: 6px; border-radius: 3px; background: var(--sunken); overflow: hidden; }
  b { display: block; height: 100%; min-width: 2px; border-radius: 3px; background: var(--accent); }
</style>

<script>
  // The numbers under a page's heading: items [{ k, v, sub }].
  let { items } = $props();
</script>

<section class="facts" aria-label="At a glance">
  {#each items as f (f.k)}
    <div><span class="k">{f.k}</span><span class="v">{f.v}</span>{#if f.sub}<span class="faint small">{f.sub}</span>{/if}</div>
  {/each}
</section>

<style>
  .facts { display: grid; grid-template-columns: repeat(4, 1fr); margin-bottom: var(--space-5); border-block: 1px solid var(--line); }
  .facts > div { display: grid; align-content: start; gap: 2px; padding: var(--space-4) var(--space-3) var(--space-4) 0; min-width: 0; overflow-wrap: anywhere; }
  .facts > div + div { padding-left: var(--space-4); border-left: 1px solid var(--line); }
  .k { font-size: var(--step--1); color: var(--ink-2); }
  .v { font-size: 1.3rem; font-weight: 500; }
  @media (max-width: 760px) {
    .facts { grid-template-columns: 1fr 1fr; }
    .facts > div:nth-child(odd) { padding-left: 0; border-left: 0; }
    .facts > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
  }
</style>

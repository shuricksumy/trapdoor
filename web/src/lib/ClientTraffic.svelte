<script>
  // A client's page: its traffic for a period, as a chart.
  import { api } from './api.js';
  import { bytes } from './format.js';
  import BarChart from './BarChart.svelte';

  // at: the client's name, URL-encoded; recorded: counts up when there is something new.
  let { at, recorded } = $props();

  const periods = [
    { key: 'last_30_days', label: '30 days', group: 'day' },
    { key: 'this_month', label: 'This month', group: 'day' },
    { key: 'last_month', label: 'Last month', group: 'day' },
    { key: 'this_year', label: 'This year', group: 'month' },
  ];
  let period = $state(periods[0]);
  let traffic = $state(null);
  $effect(() => {
    void recorded;
    const ctl = new AbortController();
    api(`/stats?preset=${period.key}&group=${period.group}&name=${at}`, { signal: ctl.signal }).then((r) => (traffic = r), () => {});
    return () => ctl.abort();
  });
</script>

<section class="panel">
  <div class="panel-head">
    <h2>Traffic</h2>
    <div class="seg" role="radiogroup" aria-label="Period">
      {#each periods as p (p.key)}<button role="radio" aria-checked={period.key === p.key} onclick={() => (period = p)}>{p.label}</button>{/each}
    </div>
  </div>
  <div class="panel-body">
    {#if traffic}
      <p class="sum"><strong>{bytes(traffic.total.download + traffic.total.upload)}</strong> <span class="muted">in total, {bytes(traffic.total.download)} down and {bytes(traffic.total.upload)} up</span></p>
      <BarChart series={traffic.series} group={traffic.group} />
    {/if}
  </div>
</section>

<style>
  .panel-head { align-items: center; }
  .seg { display: flex; flex-wrap: wrap; gap: 2px; padding: 2px; border-radius: var(--radius-s); background: var(--sunken); }
  .seg button { height: 28px; padding: 0 var(--space-3); border: 0; border-radius: 3px; background: transparent; color: var(--ink-2); font: inherit; font-size: var(--step--1); font-weight: 500; cursor: pointer; }
  .seg button:hover { color: var(--ink); }
  .seg button[aria-checked='true'] { background: var(--surface); color: var(--ink); box-shadow: 0 1px 2px rgb(0 0 0 / 12%); }
  .sum { margin-bottom: var(--space-3); }

  @media (max-width: 760px) {
    .panel-head:has(.seg) { flex-wrap: wrap; }
    .seg button { padding: 0 var(--space-2); }
  }
</style>

<script>
  // A client's page: its speed and usage limits, and how much is used.
  import { bytes } from './format.js';
  import { money, overText, quotaText, resetsIn, speedPair, usagePct } from './limits.js';

  let { row, currency, now, onchange } = $props();
  const pct = $derived(usagePct(row.used, row.limit.quota_mb));
</script>

<section class="panel">
  <div class="panel-head"><h2>Limits</h2><button class="btn small" onclick={onchange}>Change</button></div>
  <dl class="panel-body pairs">
    <div><dt>Speed</dt><dd>{speedPair(row.limit.down, row.limit.up)}</dd></div>
    <div><dt>Usage limit</dt><dd>{row.limit.quota_mb ? `${quotaText(row.limit.quota_mb)} a ${row.limit.period}` : 'none'}</dd></div>
    {#if pct != null}
      <div class="use">
        <span class="meter" class:warn={pct >= 80 && pct < 100} class:bad={pct >= 100}><i style="width: {Math.min(100, pct)}%"></i></span>
        <span class="small muted">{bytes(row.used)} used ({pct}%), starts over {resetsIn(row.period_end, now)}. Then: {overText(row.limit)}.</span>
      </div>
    {/if}
    {#if row.state === 'slowed' || row.state === 'blocked'}<div><dt>Now</dt><dd><span class="pill bad">{row.state}</span></dd></div>{/if}
    {#if row.cost}<div><dt>Cost this month</dt><dd>{money(row.cost, currency)}</dd></div>{/if}
  </dl>
</section>

<style>
  .panel-head { align-items: center; }
  .use { display: grid; gap: 6px; }
  .meter { height: 8px; border-radius: 4px; background: var(--sunken); overflow: hidden; }
  .meter i { display: block; height: 100%; background: var(--accent); }
  .meter.warn i { background: var(--warn); }
  .meter.bad i { background: var(--bad); }
</style>

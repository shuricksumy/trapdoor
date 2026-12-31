<script>
  // A client's page: the numbers at a glance.
  import { bytes, date, dateTime, duration, relative } from './format.js';
  import { moment } from './client.js';

  // fixed: the address is always the same.
  let { live, lastSeen, record, address, fixed, month, days, now } = $props();
  const online = $derived(live.length > 0);
</script>

<section class="facts" aria-label="At a glance">
  <div>
    {#if online}
      <span class="k">Online for</span><span class="v">{duration((now - new Date(live[0].connected_since)) / 1000)}</span>
      <span class="faint small">since {moment(live[0].connected_since)}</span>
    {:else}
      <span class="k">Last online</span><span class="v">{lastSeen ? relative(lastSeen, now) : record ? 'Never' : '–'}</span>
      {#if lastSeen}<span class="faint small">{dateTime(lastSeen)}</span>{/if}
    {/if}
  </div>
  <div>
    <span class="k">VPN address</span><span class="v addr">{address || '–'}</span>
    <span class="faint small">{fixed ? 'always the same' : address ? 'for this connection' : 'given when it connects'}</span>
  </div>
  <div>
    <span class="k">Traffic this month</span><span class="v">{month ? bytes(month.download + month.upload) : '–'}</span>
    {#if month}<span class="faint small">↓ {bytes(month.download)} · ↑ {bytes(month.upload)}</span>{/if}
  </div>
  <div>
    <span class="k">Time online, 30 days</span><span class="v">{days?.pct != null ? `${days.pct}%` : '–'}</span>
    {#if month}<span class="faint small">{month.sessions} {month.sessions === 1 ? 'connection' : 'connections'} this month</span>{/if}
  </div>
  <div>
    <span class="k">Traffic in all</span><span class="v">{record ? bytes(record.total.download + record.total.upload) : '–'}</span>
    {#if record?.first_seen}<span class="faint small">since {date(record.first_seen)}</span>{/if}
  </div>
</section>

<style>
  .facts { display: grid; grid-template-columns: repeat(5, 1fr); margin-bottom: var(--space-5); border-top: 1px solid var(--line); border-bottom: 1px solid var(--line); }
  .facts > div { display: grid; gap: 2px; align-content: start; min-width: 0; padding: var(--space-4) var(--space-3) var(--space-4) 0; }
  .facts > div + div { padding-left: var(--space-4); border-left: 1px solid var(--line); }
  .k { font-size: var(--step--1); color: var(--ink-2); }
  .v { font-size: 1.3rem; font-weight: 500; letter-spacing: -0.01em; }

  @media (max-width: 760px) {
    .facts { grid-template-columns: 1fr 1fr; }
    .facts > div:nth-child(odd) { padding-left: 0; border-left: 0; }
    .facts > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
    .facts > div:last-child { grid-column: 1 / -1; }
  }
</style>

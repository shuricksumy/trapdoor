<script>
  // A client's page: when it was online, a bar per day.
  import { date, duration } from './format.js';

  // days: from clientDays (client.js); calm: being offline is nothing special.
  let { at, days, calm } = $props();

  const dayText = (d) => {
    const when = new Date(d.start).toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' });
    return `${when}: ${d.seconds ? `online ${duration(d.seconds)}` : 'not connected'}`;
  };
</script>

<section class="panel">
  <div class="panel-head">
    <h2>Online, last 30 days</h2>
    <a class="small" href="/uptime?name={at}">Uptime details</a>
  </div>
  <div class="panel-body">
    <div class={{ days: true, calm }} role="img" aria-label="Online {days.pct ?? 0}% of the time">
      {#each days.days as d (d.start)}
        <i class="day" class:future={!d.parts.length} title={dayText(d)}>{#each d.parts as p, k (k)}<i class="p {p.kind}" style="flex-basis: {p.frac * 100}%"></i>{/each}</i>
      {/each}
    </div>
    <div class="ends faint small"><span>{date(days.days[0]?.start)}</span><span>Today</span></div>
    <div class={{ legend: true, faint: true, small: true, calm }}><span><i class="key on"></i>online</span><span><i class="key off"></i>not connected</span><span><i class="key none"></i>no record</span><span><i class="key"></i>server down</span></div>
  </div>
</section>

<style>
  .panel-head { align-items: center; }
  .days { display: flex; gap: 3px; height: 44px; }
  .day { flex: 1; display: flex; flex-direction: column-reverse; overflow: hidden; border-radius: 3px; box-shadow: inset 0 0 0 1px var(--line); }
  .day.future { opacity: 0.4; }
  .p { flex-shrink: 1; min-height: 4px; }
  .p.on, .key.on { background: var(--ok); }
  .p.off, .key.off { background: color-mix(in srgb, var(--bad) 30%, var(--sunken)); }
  .calm .p.off, .calm .key.off { background: color-mix(in srgb, var(--ink-3) 32%, var(--sunken)); }
  .p.none, .key.none { background: var(--sunken); }
  .ends { display: flex; justify-content: space-between; margin-top: 4px; }
  .legend { display: flex; flex-wrap: wrap; align-items: center; gap: 4px var(--space-4); margin-top: var(--space-2); }
  .legend span { display: inline-flex; align-items: center; gap: 6px; white-space: nowrap; }
  .key { width: 10px; height: 12px; border-radius: 2px; box-shadow: inset 0 0 0 1px var(--line); }

  @media (max-width: 760px) {
    .days { gap: 2px; }
  }
</style>

<script>
  // Where a client, or those of a device, person or place, connected from over
  // time (GET /places): a map and the list. query: what to ask for; clients:
  // with their labels, to say which of several it was; few: places listed at first.
  import { api, poll } from './api.js';
  import { dateTime, duration, relative } from './format.js';
  import { readOnly, toast } from './state.svelte.js';
  import { formatCoords, leftOut, placeDots } from './worldMap.js';
  import WorldMap from './WorldMap.svelte';

  let { query, clients = [], few = 6, tall = false } = $props();
  const periods = [
    { days: 30, label: '30 days' },
    { days: 90, label: '3 months' },
    { days: 365, label: 'Year' },
    { days: 0, label: 'All' },
  ];
  let days = $state(30);
  let page = $state.raw(null);
  let error = $state('');
  let picked = $state([]); // numbers of the chosen places
  let all = $state(false);
  let busy = $state(false);

  const path = $derived(`/places?${query}&days=${days}`);
  async function load() {
    const asked = path;
    try {
      const r = await api(asked);
      if (asked !== path) return; // another period was chosen meanwhile
      page = r;
      error = '';
    } catch (e) {
      if (asked === path) error = e.message;
    }
  }
  const every = $derived(page?.geo.enabled && !page.geo.ready && !page.geo.error ? 3000 : 60000); // waiting for the file
  $effect(() => {
    void path;
    return poll(load, every);
  });
  async function turnOn() {
    busy = true;
    try {
      await api('/geo', { method: 'PUT', body: { enabled: true } });
      await load();
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = false;
    }
  }

  const places = $derived(page?.places ?? []);
  const dots = $derived(placeDots(places));
  const shown = $derived(all ? places : places.filter((_, i) => i < few || picked.includes(i)));
  const choose = (d) => {
    const next = d ? d.clients.map((c) => Number(c.name)) : [];
    picked = next.join() === picked.join() ? [] : next;
  };
  const chooseRow = (i) => (picked = picked.length === 1 && picked[0] === i ? [] : [i]);
  const period = (p) => {
    days = p.days;
    picked = [];
    all = false;
  };
  const labels = $derived(new Map(clients.map((c) => [`${c.server}/${c.name}`, c.label || c.name])));
  const who = (p) => [...new Set(p.clients.map((c) => labels.get(`${c.server}/${c.name}`) ?? c.name))].join(', ');
  const rest = $derived(page ? leftOut(page.unplaced) : '');
</script>

<section class={{ panel: true, places: true, tall, quiet: !!page && !places.length }}>
  <div class="panel-head">
    <h2>Connected from</h2>
    {#if page?.geo.ready}
      <div class="seg" role="radiogroup" aria-label="Period">
        {#each periods as p (p.days)}<button role="radio" aria-checked={days === p.days} onclick={() => period(p)}>{p.label}</button>{/each}
      </div>
    {/if}
  </div>
  {#if error}
    <p class="empty">The places cannot be read: {error}</p>
  {:else if page && !page.geo.enabled}
    <div class="panel-body ask">
      <p class="small muted">A map of the places it connected from, by IP address. For this Trapdoor downloads DB-IP's free location file, about 60 MB once a month. Addresses are looked up on this server and sent to nobody.</p>
      {#if readOnly()}<p class="small faint">An admin can turn it on.</p>{:else}<button class="btn small" disabled={busy} onclick={turnOn}>{busy ? 'Turning on…' : 'Turn on'}</button>{/if}
    </div>
  {:else if page && !page.geo.ready}
    <div class="panel-body ask">
      <p class="small muted">{#if page.geo.error && !page.geo.downloading}The location file could not be downloaded: {page.geo.error}. It is tried again in some hours.{:else}Downloading the location file, about 60 MB. The map appears when it is done.{/if}</p>
      {#if page.geo.error && !page.geo.downloading && !readOnly()}<button class="btn small" disabled={busy} onclick={turnOn}>Try again now</button>{/if}
    </div>
  {:else if page && !places.length}
    <p class="empty">{rest || (days ? 'No connections in this time.' : 'No connections recorded.')}</p>
  {:else if page}
    <div class="stage"><WorldMap nodes={page.nodes} clients={dots} noun="places" selected={picked.length ? `place/${picked[0]}` : ''} onselect={choose} label="Map: where it connected from" /></div>
    <ul>
      {#each shown as p (p)}
        {@const i = places.indexOf(p)}
        <li class:picked={picked.includes(i)}>
          <i class:on={p.online} aria-hidden="true"></i>
          <span class="what">
            <button class="link" aria-pressed={picked.includes(i)} title="Show on the map" onclick={() => chooseRow(i)}>{p.spot.place || formatCoords(p.spot)}</button>
            {#if clients.length > 1}<span class="small muted">{who(p)}</span>{/if}
            <span class="small faint mono">{p.addresses.join(', ')}{p.more_addresses ? ` and ${p.more_addresses} more` : ''}</span>
          </span>
          <span class="when small">
            <span title="{dateTime(p.first)} – {dateTime(p.last)}">{p.online ? 'Online now' : relative(p.last)}</span>
            <span class="faint">{p.sessions} {p.sessions === 1 ? 'connection' : 'connections'}, {duration(p.seconds)}</span>
          </span>
        </li>
      {/each}
    </ul>
    <div class="foot small faint">
      {#if places.length > few}<button class="link small" onclick={() => (all = !all)}>{all ? 'Show fewer' : `Show all ${places.length} places`}</button>{/if}
      {#if rest}<span>{rest}</span>{/if}
      <span>The city is a guess and can be wrong. <a href="https://db-ip.com" target="_blank" rel="noopener noreferrer">IP Geolocation by DB-IP</a></span>
    </div>
  {:else}<div class="stage"></div>{/if}
</section>

<style>
  .panel-head { padding-bottom: var(--space-4); }
  .quiet { order: 1; } /* no map to show: below the rest of its column */
  .stage { height: 260px; background: var(--map-bg); }
  .seg { display: flex; flex-wrap: wrap; gap: 2px; padding: 2px; border-radius: var(--radius-s); background: var(--sunken); }
  .seg button { height: 28px; padding: 0 var(--space-3); border: 0; border-radius: 3px; background: transparent; color: var(--ink-2); font: inherit; font-size: var(--step--1); font-weight: 500; cursor: pointer; }
  .seg button:hover { color: var(--ink); }
  .seg button[aria-checked='true'] { background: var(--surface); color: var(--ink); box-shadow: 0 1px 2px rgb(0 0 0 / 12%); }
  .link { padding: 0; border: 0; background: none; color: var(--accent); font: inherit; font-weight: 500; cursor: pointer; }
  .link:hover { text-decoration: underline; }
  .link.small { font-size: var(--step--1); }
  .tall .stage { height: 340px; }
  .ask { display: flex; flex-direction: column; align-items: flex-start; gap: var(--space-3); }
  ul { list-style: none; margin: 0; padding: 0; }
  li { display: flex; align-items: flex-start; gap: var(--space-3); padding: var(--space-3) var(--space-5); border-bottom: 1px solid var(--line); }
  li.picked { background: var(--accent-soft); }
  i { flex: none; width: 8px; height: 8px; margin-top: 7px; border-radius: 50%; background: var(--map-past); }
  i.on { background: var(--map-ok); }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; align-items: flex-start; gap: 2px; overflow-wrap: anywhere; }
  .what .link { text-align: left; }
  .when { display: flex; flex-direction: column; align-items: flex-end; gap: 2px; text-align: right; }
  .foot { display: flex; flex-wrap: wrap; gap: 4px var(--space-4); padding: var(--space-3) var(--space-5); }
  @media (max-width: 640px) {
    .panel-head { flex-wrap: wrap; }
    .seg button { padding: 0 var(--space-2); }
    .stage, .tall .stage { height: 220px; }
  }
</style>

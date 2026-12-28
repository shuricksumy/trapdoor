<script module>
  const HIDDEN = 'td-map-hidden';
  const stored = (key) => {
    try {
      return localStorage.getItem(key) === '1';
    } catch {
      return false;
    }
  };
</script>

<script>
  // The world map (GET /map): every node and client on Home; with server (its
  // entry of the server list) only that one's, on its Overview.
  import { api, poll } from './api.js';
  import { dateTime, relative } from './format.js';
  import { triedText } from './emergency.js';
  import { clientPage } from './client.js';
  import { devicePage, ownerPage } from './owners.js';
  import { readOnly, selectServer, toast } from './state.svelte.js';
  import { counts, forServer, hereText, subOf, titleOf, toneOf, whyText } from './worldMap.js';
  import LocationDialog from './LocationDialog.svelte';
  import WorldMap from './WorldMap.svelte';

  let { server = null } = $props();
  // Hidden on Home and on the Overviews separately.
  // svelte-ignore state_referenced_locally
  const key = server ? `${HIDDEN}-overview` : HIDDEN;
  let hidden = $state(stored(key));
  let whole = $state(null);
  const page = $derived(whole && server ? forServer(whole, server.id, server.host) : whole);
  let error = $state('');
  let full = $state(false);
  let chosen = $state(''); // key of the chosen dot
  let picked = $state([]); // its clients ("server/name")
  let others = $state(false); // list those that are not on the map
  let busy = $state(false);
  let locate = $state();

  async function load() {
    try {
      whole = await api('/map');
      error = '';
    } catch (e) {
      error = e.message;
    }
  }
  const every = $derived(page?.geo.enabled && !page.geo.ready && !page.geo.error ? 3000 : 30000); // waiting for the file
  $effect(() => {
    if (!hidden) return poll(load, every);
  });
  function show(on) {
    hidden = !on;
    full = false;
    try {
      if (on) localStorage.removeItem(key);
      else localStorage.setItem(key, '1');
    } catch {
      /* private window: until the next reload */
    }
  }
  async function turnOn() {
    busy = true;
    try {
      whole.geo = await api('/geo', { method: 'PUT', body: { enabled: true } });
      await load();
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = false;
    }
  }

  const n = $derived(page && counts(page));
  const id = (c) => `${c.server}/${c.name}`;
  const list = $derived((page?.clients ?? []).filter((c) => picked.includes(id(c))));
  function select(dot) {
    others = false;
    chosen = dot?.key === chosen ? '' : (dot?.key ?? '');
    picked = chosen ? dot.clients.map(id) : [];
  }
  const close = () => ((chosen = ''), (picked = []), (others = false));
  function keys(e) {
    if (e.key !== 'Escape' || document.querySelector('dialog[open]')) return;
    if (picked.length || others) close();
    else full = false;
  }
  // No page behind the full screen that scrolls.
  $effect(() => {
    document.documentElement.classList.toggle('map-full', full);
    return () => document.documentElement.classList.remove('map-full');
  });
  const lostNodes = $derived((page?.nodes ?? []).filter((x) => !x.spot && !x.hidden));
</script>

<svelte:window onkeydown={keys} />

{#snippet row(c)}
  <li>
    <span class="state {toneOf(c)}" aria-hidden="true"></span>
    <span class="who">
      <a href={c.device ? devicePage(c.device.id) : clientPage(c.name)} onclick={() => !c.device && selectServer(c.server)}><strong>{titleOf(c)}</strong></a>
      <span class="sub">{#if c.spot}{subOf(c)}{:else}{whyText(c)}{/if}</span>
      <span class="sub" title={c.online ? dateTime(c.since) : c.last_seen ? dateTime(c.last_seen) : undefined}>{#if c.tried}Blocked. It tried to connect {triedText(c.tried)}{:else if c.online}Online since {relative(c.since)}{:else if c.last_seen}Offline, last seen {relative(c.last_seen)}{:else}Never online{/if}</span>
    </span>
    {#if !readOnly() && !c.tried}
      {#if c.device}<button class="place" onclick={() => locate.edit('device', c.device.id, c.device.name)}>Location</button>
      {:else if c.owner?.kind === 'place'}<button class="place" onclick={() => locate.edit('owner', c.owner.id, c.owner.name)}>Location</button>{/if}
    {/if}
  </li>
{/snippet}

{#if hidden}
  <p class="hidden-map"><button class="link small" onclick={() => show(true)}>Show the map</button></p>
{:else}
  <section class="world" class:full aria-label="Map of the connections">
    <div class="stage">
      <WorldMap nodes={page?.nodes} clients={page?.clients} selected={chosen} onselect={select} wheel={full} label="Map: nodes and clients">
        <div class="hud">
          <h2>Connections</h2>
          {#if error}<span class="bad">Cannot be read: {error}</span>
          {:else if n}
            <span class="count"><i class="ok"></i>{n.online} online</span>
            {#if n.bad}<span class="count"><i class="bad"></i>{n.bad} offline</span>{/if}
            {#if n.blocked}<span class="count"><i class="blocked"></i>{n.blocked} blocked, {n.blocked === 1 ? 'tries' : 'try'} to connect</span>{/if}
            {#if n.unplaced && page.geo.enabled}<button class="count" aria-expanded={others} onclick={() => ((others = !others), (chosen = ''), (picked = []))}>{n.unplaced} not on the map</button>{/if}
          {/if}
        </div>
        <div class="corner">
          <button onclick={() => (full = !full)}>{full ? 'Close' : 'Full screen'}</button>
          {#if !full}<button onclick={() => show(false)}>Hide</button>{/if}
        </div>
        {#if page?.geo.ready}<a class="credit" href="https://db-ip.com" target="_blank" rel="noopener noreferrer">IP Geolocation by DB-IP</a>{/if}
      </WorldMap>
    </div>
    {#if list.length || (others && page?.unplaced.length)}
      <div class="card" role="region" aria-label="Clients here">
        <div class="card-head"><strong>{others ? 'Not on the map' : hereText(list)}</strong><button aria-label="Close" onclick={close}>×</button></div>
        <ul>{#each others ? page.unplaced : list as c (id(c))}{@render row(c)}{/each}</ul>
      </div>
    {:else if page && !page.geo.enabled && !readOnly()}
      <div class="card ask">
        <p><strong>Show clients by their IP address?</strong></p>
        <p class="sub">Trapdoor then downloads DB-IP's free location file, about 60 MB once a month. Addresses are looked up on this server and sent to nobody. The city is a guess and can be wrong.</p>
        <div class="acts"><button class="go" disabled={busy} onclick={turnOn}>{busy ? 'Turning on…' : 'Turn on'}</button><span class="sub">Or set a location for each device or place.</span></div>
      </div>
    {:else if page?.geo.enabled && !page.geo.ready}
      <div class="card ask">
        <p class="sub">{#if page.geo.error && !page.geo.downloading}The location file could not be downloaded: {page.geo.error}. It is tried again in some hours.{:else}Downloading the location file, about 60 MB. The clients appear when it is done.{/if}</p>
        {#if page.geo.error && !page.geo.downloading && !readOnly()}<div class="acts"><button class="go" disabled={busy} onclick={turnOn}>Try again now</button></div>{/if}
      </div>
    {:else if page && lostNodes.length && !readOnly()}
      <div class="card ask">
        <p class="sub">Where is {lostNodes.length === 1 ? 'this node' : 'each of these nodes'}? Lines to it are drawn once it is on the map.</p>
        <div class="acts">{#each lostNodes as x (x.host)}<button class="go" onclick={() => locate.edit('node', x.host, `node ${x.name}`)}>Place {x.name}</button>{/each}</div>
      </div>
    {/if}
  </section>
{/if}
<LocationDialog bind:this={locate} onsaved={load} />

<style>
  :global(html.map-full) { overflow: hidden; }
  .world { position: relative; margin-bottom: var(--space-5); border-radius: var(--radius-m); overflow: hidden; background: var(--map-bg); color: var(--map-ink); border: 1px solid var(--map-line); }
  .stage { height: clamp(300px, 34vw, 460px); }
  .world.full { position: fixed; inset: 0; z-index: 60; margin: 0; border: 0; border-radius: 0; }
  .world.full .stage { height: 100%; }
  h2 { font-size: var(--step-0); }
  .hud { position: absolute; top: var(--space-3); left: var(--space-4); right: 150px; display: flex; flex-wrap: wrap; align-items: center; gap: 4px var(--space-4); min-height: 30px; font-size: var(--step--1); pointer-events: none; }
  .hud button { pointer-events: auto; }
  .count { display: inline-flex; align-items: center; gap: 6px; padding: 0; border: 0; background: none; color: inherit; font: inherit; }
  button.count { text-decoration: underline; text-underline-offset: 2px; cursor: pointer; }
  i, .state { flex: none; width: 8px; height: 8px; border-radius: 50%; background: var(--map-off); }
  i.ok, .state.ok { background: var(--map-ok); box-shadow: 0 0 8px var(--map-ok); }
  i.bad, .state.bad { background: var(--map-bad); box-shadow: 0 0 8px var(--map-bad); }
  i.blocked, .state.blocked { background: var(--map-blocked); box-shadow: 0 0 8px var(--map-blocked); }
  .bad { color: var(--map-bad-ink); }
  i.bad { color: inherit; }
  .corner { position: absolute; right: var(--space-3); bottom: var(--space-3); display: flex; gap: 4px; }
  .corner button, .place, .go { height: 30px; padding: 0 10px; border: 1px solid var(--map-line); border-radius: var(--radius-s); background: var(--map-button); color: var(--map-ink); font: inherit; font-size: var(--step--1); font-weight: 500; cursor: pointer; }
  .corner button:hover, .place:hover { border-color: var(--map-node); }
  .go { border-color: var(--map-node); background: var(--map-node); color: var(--map-bg); }
  .credit { position: absolute; left: 50%; bottom: 6px; transform: translateX(-50%); color: var(--map-sub); font-size: 11px; }
  .card { position: absolute; left: var(--space-3); bottom: var(--space-3); width: min(340px, calc(100% - 24px)); max-height: calc(100% - 70px); overflow: auto; padding: var(--space-3) var(--space-4); border: 1px solid var(--map-line); border-radius: var(--radius-m); background: var(--map-card); font-size: var(--step--1); }
  .card-head { display: flex; justify-content: space-between; align-items: center; gap: var(--space-2); }
  .card-head button { width: 28px; height: 28px; margin-right: -8px; border: 0; background: none; color: inherit; font-size: 20px; line-height: 1; cursor: pointer; }
  .card ul { list-style: none; margin: 0; padding: 0; }
  .card li { display: flex; gap: var(--space-3); align-items: flex-start; padding: var(--space-2) 0; border-top: 1px solid var(--map-line); }
  .state { margin-top: 6px; }
  .who { display: grid; flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .card a { color: var(--map-link); }
  .sub { color: var(--map-sub); }
  .place { height: 26px; }
  .ask { display: grid; gap: var(--space-2); }
  .acts { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2) var(--space-3); }
  .hidden-map { margin: 0 0 var(--space-4); text-align: right; }
  .link { padding: 0; border: 0; background: none; color: var(--ink-3); font: inherit; font-size: var(--step--1); text-decoration: underline; cursor: pointer; }
  @media (max-width: 760px) {
    .stage { height: 300px; }
    .world:not(.full) .card { position: static; width: auto; max-height: 320px; border: 0; border-top: 1px solid var(--map-line); border-radius: 0; }
    .hud { right: 130px; }
    .credit { left: var(--space-3); transform: none; }
  }
</style>

<script>
  // People, places and devices: whom the connections of every server belong
  // to. /people?tab=… is a list, ?id=… a person or place, ?device=… a device.
  import { onMount } from 'svelte';
  import { api, poll } from '../lib/api.js';
  import { bytes } from '../lib/format.js';
  import { readOnly, route, setQuery } from '../lib/state.svelte.js';
  import { assign } from '../lib/ownerActions.js';
  import { devicePage, deviceStatus, findConnections, findDevices, findOwners, keyOf, nameFromEmail, ownerPage, ownerSorts, ownerStatus, ownerTotals, sortOwners, suggestions } from '../lib/owners.js';
  import { paginate, savedSize } from '../lib/pager.js';
  import ConnectionPicker from '../lib/ConnectionPicker.svelte';
  import Device from '../lib/Device.svelte';
  import DeviceForm from '../lib/DeviceForm.svelte';
  import GiveDialog from '../lib/GiveDialog.svelte';
  import Owner from '../lib/Owner.svelte';
  import OwnerForm from '../lib/OwnerForm.svelte';
  import OwnerIcon from '../lib/OwnerIcon.svelte';
  import Pager from '../lib/Pager.svelte';

  // App.svelte makes a new page for another person, place or device.
  const id = Number(route.query.get('id')) || 0;
  const deviceID = Number(route.query.get('device')) || 0;
  let page = $state(null);
  let error = $state('');
  async function load() {
    try {
      page = await api('/owners');
      error = '';
    } catch (e) {
      error = e.message;
    }
  }
  onMount(() => poll(load, 15000));

  const owner = $derived(page?.owners.find((o) => o.id === id));
  const device = $derived(page?.devices.find((d) => d.id === deviceID));
  const owners = $derived(new Map(page?.owners.map((o) => [o.id, o])));
  const nameOf = $derived.by(() => {
    const m = new Map(page?.servers.map((s) => [s.id, s.name]));
    return (x) => m.get(x) ?? x;
  });
  const silent = $derived(page?.servers.filter((s) => s.error) ?? []);

  // The lists: the search goes over all of them, so the tabs count what it finds.
  let tab = $state(route.query.get('tab') || 'people');
  let search = $state(route.query.get('q') ?? '');
  let sort = $state(route.query.get('sort') || 'name');
  let at = $state(1);
  let size = $state(savedSize());
  $effect(() => {
    if (!id && !deviceID) setQuery({ tab: tab === 'people' ? '' : tab, q: search, sort: sort === 'name' ? '' : sort });
  });
  $effect(() => {
    void [tab, search, sort];
    at = 1;
  });
  const of = (kind) => findOwners(page?.owners.filter((o) => o.kind === kind) ?? [], page?.devices ?? [], search);
  // A device is judged as its owner: at a place it should be online.
  const devices = $derived(findDevices(page?.devices ?? [], page?.owners ?? [], search).map((d) => ({ ...d, kind: owners.get(d.owner_id)?.kind ?? 'person' })));
  const lists = $derived({ people: of('person'), places: of('place'), devices });
  const free = $derived(findConnections(page?.free ?? [], search, page?.servers));
  const tabs = $derived([
    { key: 'people', label: 'People', n: lists.people.length },
    { key: 'places', label: 'Places', n: lists.places.length },
    { key: 'devices', label: 'Devices', n: devices.length },
    { key: 'free', label: 'Not assigned', n: free.length },
  ]);
  const shown = $derived(paginate(sortOwners(lists[tab] ?? [], sort), at, size));
  const none = {
    people: 'No people yet. A person can have many devices, and each device many connections.',
    places: 'No places yet. A place has devices that stay there: routers, media servers.',
    devices: 'No devices yet. A device, like a phone or a router, holds its connections to every node.',
  };
  const devicesOf = (o) => page.devices.filter((d) => d.owner_id === o.id);

  let form = $state();
  let deviceForm = $state();
  let giving = $state();
  let chosen = $state(new Set());
  let busy = $state(false);
  const picked = $derived(page?.free.filter((c) => chosen.has(keyOf(c))) ?? []);
  const hints = $derived(page ? suggestions(page.free, page.owners) : []);
  async function give(o, clients) {
    busy = true;
    if (await assign({ type: 'owner', id: o.id, name: o.name }, clients)) await saved();
    busy = false;
  }
  function saved() {
    chosen = new Set();
    return load();
  }
</script>

{#if error}<div class="banner bad" role="alert">Could not load people and places: {error}</div>{/if}
{#if id || deviceID}
  {#if deviceID && device}<Device {device} {page} {nameOf} reload={load} />
  {:else if id && owner}<Owner {owner} {page} {nameOf} reload={load} />
  {:else if page}<section class="panel"><p class="empty">It was deleted. <a href="/people">People & places</a></p></section>
  {:else if !error}<p class="muted">Loading…</p>{/if}
{:else}
  <header class="head">
    <div>
      <h1>People & places</h1>
      <p class="muted">Who uses which device, and the device's connections on every node.</p>
    </div>
    <div class="buttons">
      <button class="btn" onclick={() => deviceForm.create()}>Add a device</button>
      <button class="btn primary" onclick={() => form.create(tab === 'places' ? 'place' : 'person')}>Add a person or place</button>
    </div>
  </header>

  {#each silent as s (s.id)}<div class="banner warn">{s.name} does not answer, so its connections are not up to date: {s.error}</div>{/each}

  <div class="toolbar">
    <div class="tabs" role="tablist" aria-label="Lists">
      {#each tabs as t (t.key)}<button role="tab" aria-selected={tab === t.key} onclick={() => (tab = t.key)}>{t.label}{#if page}<span class="count">{t.n}</span>{/if}</button>{/each}
    </div>
    <div class="find">
      <input class="search" type="search" placeholder="Name, device, email…" aria-label="Search" bind:value={search} />
      {#if tab !== 'free'}<select aria-label="Sort" bind:value={sort}>{#each ownerSorts as s (s.key)}<option value={s.key}>{s.label}</option>{/each}</select>{/if}
    </div>
  </div>

  {#if !page}
    {#if !error}<p class="muted">Loading…</p>{/if}
  {:else if tab === 'free'}
    <section class="panel"><div class="panel-body free">
      {#if !page.free.length}
        <p class="muted">{page.owners.length || page.devices.length ? 'Every connection is assigned.' : 'No clients yet: add them on their server.'}</p>
      {:else}
        {#if hints.length && !readOnly() && !search}
          <div class="hints">
            <h3>By their email address</h3>
            <ul>
              {#each hints.slice(0, 5) as h (h.email)}
                <li>
                  <span><strong>{h.email}</strong>{' '}<span class="muted small">{h.clients.map((c) => c.label || c.name).join(', ')}</span></span>
                  {#if h.owner}<button class="btn small" disabled={busy} onclick={() => give(h.owner, h.clients)}>Give to {h.owner.name}</button>
                  {:else}<button class="btn small" onclick={() => form.create('person', { name: nameFromEmail(h.email), email: h.email }, h.clients)}>Add as a person</button>{/if}
                </li>
              {/each}
            </ul>
          </div>
        {/if}
        <ConnectionPicker list={free} servers={page.servers} bind:chosen searchable={false} paged disabled={() => (readOnly() ? ' ' : '')} />
        <div class="give admin-only">
          <span class="small muted">{picked.length} chosen</span>
          <button class="btn primary" disabled={!picked.length} onclick={() => giving.give(picked, page)}>Assign…</button>
        </div>
      {/if}
    </div></section>
  {:else}
    <section class="panel">
      {#if shown.total}
        <div class="cols titles" aria-hidden="true">
          <span>{{ people: 'Person', places: 'Place', devices: 'Device' }[tab]}</span><span>Status</span><span>{tab === 'devices' ? 'Belongs to' : 'Devices'}</span><span class="n">Connections</span><span class="n">This month</span>
        </div>
        <ul class="rows">
          {#each shown.rows as o (o.id)}
            {@const st = (tab === 'devices' ? deviceStatus : ownerStatus)(o, nameOf)}
            {@const t = ownerTotals(o.clients)}
            {@const mine = tab === 'devices' ? [] : devicesOf(o)}
            {@const who = tab === 'devices' ? owners.get(o.owner_id) : null}
            <li>
              <a class="cols" href={tab === 'devices' ? devicePage(o.id) : ownerPage(o.id)}>
                <span class="name"><span class={{ icon: true, on: t.online }}><OwnerIcon kind={tab === 'devices' ? 'device' : o.kind} /></span><span class="txt"><strong>{o.name}</strong>{#if tab === 'devices' ? o.comment : o.email}<small title={tab === 'devices' ? o.comment : o.email}>{tab === 'devices' ? o.comment : o.email}</small>{/if}</span></span>
                <span class="state"><span class="pill {st.tone}">{st.label}</span>{#if st.detail}<small title={st.detail}>{st.detail}</small>{/if}</span>
                <span class="mid">{#if tab === 'devices'}{#if who}<OwnerIcon kind={who.kind} size={14} />{' '}{who.name}{:else}<span class="faint">Nobody's</span>{/if}{:else if mine.length}{mine.slice(0, 3).map((d) => d.name).join(', ')}{#if mine.length > 3}{' '}<span class="faint">and {mine.length - 3} more</span>{/if}{:else}<span class="faint">No devices</span>{/if}</span>
                <span class={{ n: true, total: true, faint: !t.all }}>{t.all}</span>
                <span class={{ n: true, faint: !(t.upload + t.download) }}>{bytes(t.upload + t.download)}</span>
              </a>
            </li>
          {/each}
        </ul>
        <Pager bind:page={at} bind:size info={shown} label="Pages" />
      {:else}<p class="empty">{search ? 'Nothing here matches. The other tabs show what they found.' : none[tab]}</p>{/if}
    </section>
  {/if}
{/if}
<OwnerForm bind:this={form} onsaved={saved} />
<DeviceForm bind:this={deviceForm} owners={page?.owners ?? []} onsaved={saved} />
<GiveDialog bind:this={giving} onsaved={saved} />

<style>
  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: var(--space-4); margin-bottom: var(--space-5); }
  .head p { margin-top: var(--space-1); }
  .buttons { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  .banner { margin-bottom: var(--space-3); }
  .toolbar { display: flex; flex-wrap: wrap; gap: var(--space-3); align-items: center; justify-content: space-between; margin-bottom: var(--space-3); }
  .tabs { display: flex; flex-wrap: wrap; gap: 2px; }
  .tabs button { display: inline-flex; align-items: center; gap: 6px; height: 32px; padding: 0 var(--space-3); border: 0; border-radius: var(--radius-s); background: transparent; color: var(--ink-2); font: inherit; font-weight: 500; cursor: pointer; }
  .tabs button:hover { color: var(--ink); background: var(--sunken); }
  .tabs button[aria-selected='true'] { color: var(--ink); background: var(--surface); box-shadow: inset 0 0 0 1px var(--line); }
  .count { font-size: 12px; color: var(--ink-3); }
  .find { display: flex; gap: var(--space-2); }
  .search { width: 220px; }

  .rows { list-style: none; margin: 0; padding: 0; }
  .rows li + li { border-top: 1px solid var(--line); }
  /* Every row is its own grid: only fixed and fr widths keep the columns in line. */
  .cols { display: grid; grid-template-columns: minmax(0, 1.5fr) minmax(0, 1.6fr) minmax(0, 1.2fr) 92px 92px; align-items: center; gap: var(--space-2) var(--space-4); padding: var(--space-3) var(--space-5); }
  .titles { padding-block: var(--space-2); border-bottom: 1px solid var(--line); color: var(--ink-3); font-size: 12px; font-weight: 500; }
  .rows a { min-height: 64px; color: inherit; text-decoration: none; }
  .n { text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .rows a:hover { background: color-mix(in srgb, var(--sunken) 55%, transparent); }
  .name { display: flex; align-items: center; gap: var(--space-3); min-width: 0; }
  .txt, .state { display: grid; min-width: 0; }
  .state { justify-items: start; gap: 2px; }
  .mid { font-size: var(--step--1); overflow-wrap: anywhere; }
  .mid :global(svg) { vertical-align: -2px; color: var(--ink-2); }
  strong { font-weight: 600; overflow-wrap: anywhere; }
  small { display: block; color: var(--ink-2); font-size: var(--step--1); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; }
  .icon { flex: none; display: grid; place-items: center; width: 34px; height: 34px; border-radius: 50%; background: var(--sunken); color: var(--ink-2); }
  .icon.on { background: var(--accent-soft); color: var(--accent); }

  .free { display: grid; gap: var(--space-4); }
  .hints { padding: var(--space-3) var(--space-4); border-radius: var(--radius-m); background: var(--sunken); }
  .hints h3 { margin: 0 0 var(--space-2); font-size: var(--step--1); }
  .hints ul { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-2); }
  .hints li { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--space-2) var(--space-3); }
  .hints li > span { min-width: 0; overflow-wrap: anywhere; }
  .give { display: flex; align-items: center; justify-content: flex-end; gap: var(--space-3); }

  @media (max-width: 760px) {
    .find { width: 100%; }
    .search { flex: 1; width: auto; }
    .titles, .total { display: none; }
    .rows a { grid-template-columns: minmax(0, 1fr) auto; padding: var(--space-3) var(--space-4); }
    .mid { grid-row: 2; }
    .state { justify-items: end; }
    .state small { display: none; }
  }
</style>

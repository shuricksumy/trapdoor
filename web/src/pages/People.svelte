<script>
  // People & places: whom the connections of every server belong to.
  // /people?id=… is one person or place.
  import { onMount } from 'svelte';
  import { api, poll } from '../lib/api.js';
  import { bytes } from '../lib/format.js';
  import { readOnly, route } from '../lib/state.svelte.js';
  import { assign } from '../lib/ownerActions.js';
  import { keyOf, nameFromEmail, ownerPage, ownerStatus, ownerTotals, suggestions } from '../lib/owners.js';
  import ConnectionPicker from '../lib/ConnectionPicker.svelte';
  import Owner from '../lib/Owner.svelte';
  import OwnerForm from '../lib/OwnerForm.svelte';
  import OwnerIcon from '../lib/OwnerIcon.svelte';

  const id = Number(route.query.get('id')) || 0;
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
  const nameOf = $derived.by(() => {
    const m = new Map(page?.servers.map((s) => [s.id, s.name]));
    return (x) => m.get(x) ?? x;
  });
  const groups = $derived([
    { kind: 'person', title: 'People', none: 'Nobody yet. A person can have many connections, also several on one phone.' },
    { kind: 'place', title: 'Places', none: 'No places yet. A place has devices that stay there: routers, media servers.' },
  ].map((g) => ({ ...g, list: page?.owners.filter((o) => o.kind === g.kind) ?? [] })));
  const silent = $derived(page?.servers.filter((s) => s.error) ?? []);

  let form = $state();
  let chosen = $state(new Set());
  let target = $state('');
  let busy = $state(false);
  const picked = $derived(page?.free.filter((c) => chosen.has(keyOf(c))) ?? []);
  const hints = $derived(page ? suggestions(page.free, page.owners) : []);
  async function give(o, clients) {
    busy = true;
    if (await assign(o, clients)) {
      chosen = new Set();
      await load();
    }
    busy = false;
  }
  function giveChosen() {
    if (target === 'new') form.create('person', {}, picked);
    else give(page.owners.find((o) => String(o.id) === target), picked);
  }
  function saved() {
    chosen = new Set();
    load();
  }
</script>

{#if error}<div class="banner bad" role="alert">Could not load people and places: {error}</div>{/if}
{#if id}
  {#if owner}<Owner {owner} {page} {nameOf} reload={load} />
  {:else if page}<section class="panel"><p class="empty">This person or place was deleted. <a href="/people">People & places</a></p></section>
  {:else if !error}<p class="muted">Loading…</p>{/if}
{:else}
  <header class="head">
    <div>
      <h1>People & places</h1>
      <p class="muted">Whom each connection belongs to, on every server. It only groups them: nothing changes for the devices.</p>
    </div>
    <button class="btn primary" onclick={() => form.create()}>Add a person or place</button>
  </header>

  {#each silent as s (s.id)}<div class="banner warn">{s.name} does not answer, so its connections are not up to date: {s.error}</div>{/each}

  {#if page}
    {#each groups as g (g.kind)}
      <section class="group" aria-label={g.title}>
        <h2>{g.title}</h2>
        {#if g.list.length}
          <div class="cards">
            {#each g.list as o (o.id)}
              {@const st = ownerStatus(o, nameOf)}
              {@const t = ownerTotals(o.clients)}
              <a class="card" href={ownerPage(o.id)}>
                <span class="top"><span class={{ icon: true, on: t.online }}><OwnerIcon kind={o.kind} /></span><strong>{o.name}</strong></span>
                <span><span class="pill {st.tone}">{st.label}</span></span>
                <span class="small muted detail">{st.detail}</span>
                <span class="small faint foot"><span>{t.all} {t.all === 1 ? 'connection' : 'connections'}</span><span title="All its connections, this month">{bytes(t.upload + t.download)} this month</span></span>
              </a>
            {/each}
          </div>
        {:else}<p class="muted small">{g.none}</p>{/if}
      </section>
    {/each}

    <section class="panel">
      <div class="panel-head"><h2>Belong to nobody yet</h2><span class="muted small">{page.free.length}</span></div>
      <div class="panel-body free">
        {#if !page.free.length}
          <p class="muted">{page.owners.length ? 'Every connection has its person or place.' : 'No clients yet: add them on their server.'}</p>
        {:else}
          {#if hints.length && !readOnly()}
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
          <ConnectionPicker list={page.free} servers={page.servers} bind:chosen disabled={() => (readOnly() ? ' ' : '')} />
          <div class="give admin-only">
            <span class="small muted">{picked.length} chosen</span>
            <select bind:value={target} aria-label="Give them to">
              <option value="" disabled>Give to…</option>
              {#each groups as g (g.kind)}{#if g.list.length}<optgroup label={g.title}>{#each g.list as o (o.id)}<option value={String(o.id)}>{o.name}</option>{/each}</optgroup>{/if}{/each}
              <option value="new">Someone new…</option>
            </select>
            <button class="btn primary" disabled={busy || !picked.length || !target} onclick={giveChosen}>Give</button>
          </div>
        {/if}
      </div>
    </section>
  {:else if !error}<p class="muted">Loading…</p>{/if}
{/if}
<OwnerForm bind:this={form} onsaved={saved} />

<style>
  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: var(--space-4); margin-bottom: var(--space-5); }
  .head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-3); }
  .group { margin-bottom: var(--space-5); }
  .group h2 { margin-bottom: var(--space-3); }
  .cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(250px, 100%), 1fr)); gap: var(--space-3); }
  .card { display: grid; grid-template-rows: auto auto 1fr auto; gap: var(--space-2); padding: var(--space-4); border: 1px solid var(--line); border-radius: var(--radius-m); background: var(--surface); color: inherit; text-decoration: none; min-width: 0; }
  .card:hover { border-color: var(--accent); }
  .top { display: flex; align-items: center; gap: var(--space-3); min-width: 0; }
  .top strong { font-size: var(--step-1); font-weight: 600; overflow-wrap: anywhere; }
  .icon { flex: none; display: grid; place-items: center; width: 34px; height: 34px; border-radius: 50%; background: var(--sunken); color: var(--ink-2); }
  .icon.on { background: var(--accent-soft); color: var(--accent); }
  .detail { overflow-wrap: anywhere; }
  .foot { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0 var(--space-3); padding-top: var(--space-2); border-top: 1px solid var(--line); }
  .free { display: grid; gap: var(--space-4); }
  .hints { padding: var(--space-3) var(--space-4); border-radius: var(--radius-m); background: var(--sunken); }
  .hints h3 { margin: 0 0 var(--space-2); font-size: var(--step--1); }
  .hints ul { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-2); }
  .hints li { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--space-2) var(--space-3); }
  .hints strong { font-weight: 500; }
  .hints li > span { min-width: 0; overflow-wrap: anywhere; }
  .give { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: var(--space-3); }
</style>

<script>
  // The list of clients, the same for OpenVPN, WireGuard and AmneziaWG.
  // rows: clientRows(); actions(row): the first button of a row. A click
  // on a row or Details opens the client's page, where everything that
  // changes a client is. place: a server of the group → its short name.
  import { dateTime, date, duration, relative, bytes } from './format.js';
  import { clientPage, findRows, listFilters, listSorts, nextSort, sortedAs } from './client.js';
  import { placePage, placeText } from './owners.js';
  import { timeLeft } from './emergency.js';
  import { navigate, route, setQuery } from './state.svelte.js';
  import Pager from './Pager.svelte';
  import { paginate, savedSize } from './pager.js';

  let { rows, loaded = false, empty = '', selecting = false, selected = $bindable(new Set()), actions, place = null } = $props();

  const filters = $derived(listFilters());
  const wanted = route.query.get('show') ?? 'all';
  // 'revoked' and 'valid': addresses from before 0.20
  let filter = $state({ revoked: 'off', valid: 'all' }[wanted] ?? wanted);
  let search = $state(route.query.get('q') ?? '');
  let sort = $state(route.query.get('sort') ?? 'name');
  $effect(() => setQuery({ q: search, show: filter === 'all' ? '' : filter, sort: sort === 'name' ? '' : sort }));

  const tab = $derived(filters.find((f) => f.key === filter) ?? filters[0]);
  const found = $derived(findRows(rows.filter(tab.which), { search, sort }));
  const most = $derived(Math.max(1, ...rows.map((r) => r.traffic)));
  let page = $state(1);
  let size = $state(savedSize());
  $effect(() => {
    void [filter, search, sort];
    page = 1;
  });
  const shown = $derived(paginate(found, page, size));

  const base = $derived(sort.replace('-', ''));

  const canSelect = (r) => r.state !== 'off';
  const selectable = $derived(shown.rows.filter(canSelect));
  const all = $derived(selectable.length > 0 && selectable.every((r) => selected.has(r.name)));
  function toggle(name) {
    const s = new Set(selected);
    if (!s.delete(name)) s.add(name);
    selected = s;
  }
  const toggleAll = () => (selected = all ? new Set() : new Set(selectable.map((r) => r.name)));

  function open(e, r) {
    if (e.target.closest('a, button, input, details, label') || getSelection()?.toString()) return;
    if (selecting) canSelect(r) && toggle(r.name);
    else navigate(clientPage(r.name));
  }
  const now = $derived.by(() => (void rows, Date.now()));
</script>

<div class="toolbar">
  <div class="tabs" role="tablist" aria-label="Filter">
    {#each filters as f (f.key)}
      {@const n = rows.filter(f.which).length}
      {#if n || ['all', 'online', 'offline'].includes(f.key) || f.key === filter}
        <button role="tab" aria-selected={tab.key === f.key} onclick={() => (filter = f.key)}>{f.label}<span class="count">{n}</span></button>
      {/if}
    {/each}
  </div>
  <div class="find">
    <input class="search" type="search" placeholder="Name, person, address…" aria-label="Search" bind:value={search} />
    <!-- Phones have no column headers to click -->
    <div class="sort">
      <select aria-label="Sort by" bind:value={() => base, (v) => (sort = v)}>{#each listSorts as s (s.key)}<option value={s.key}>{s.phone ?? s.label}</option>{/each}</select>
      <button class="btn" aria-label="Reverse the order" onclick={() => (sort = nextSort(sort, base))}>{sortedAs(sort, base) === 'descending' ? '↓' : '↑'}</button>
    </div>
  </div>
</div>

<section class="panel">
  {#if !loaded}
    <p class="empty">Loading…</p>
  {:else if found.length === 0}
    <p class="empty">{rows.length ? 'No clients match.' : empty}</p>
  {:else}
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            {#if selecting}<th class="sel"><input type="checkbox" checked={all} disabled={!selectable.length} onchange={toggleAll} aria-label="Select all shown" /></th>{/if}
            {#each listSorts as s (s.key)}
              {@const dir = sortedAs(sort, s.key)}
              <th aria-sort={dir ?? 'none'}><button class="by" onclick={() => (sort = nextSort(sort, s.key))}>{s.label}<i class={{ arrow: true, on: dir }} aria-hidden="true">{(dir ?? (s.down ? 'descending' : 'ascending')) === 'descending' ? '↓' : '↑'}</i></button></th>
            {/each}<th><span class="sr">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each shown.rows as r (r.name)}
            <tr class={{ emergency: r.emergency, dim: r.state === 'off', picked: selecting && selected.has(r.name), selecting }} onclick={(e) => open(e, r)}>
              {#if selecting}
                <td class="sel">{#if canSelect(r)}<input type="checkbox" checked={selected.has(r.name)} onchange={() => toggle(r.name)} aria-label="Select {r.label}" />{/if}</td>
              {/if}
              <td class="c-name">
                <div class="client">
                  <span class={{ avatar: true, on: r.online }} aria-hidden="true">{r.label.slice(0, 1).toUpperCase()}</span>
                  <div class="names">
                    <a class="client-link" href={clientPage(r.name)}>{r.label}</a>{#if r.notify}<span class="bell" title="Online / offline messages on">🔔</span>{/if}{#if r.note}<span class="bell" title={r.note}>📝</span>{/if}{#if r.alwaysOn}<span class="tag" title="It should always be online">Always on</span>{/if}{#if r.owner}<a class="tag owner" href={placePage(r.owner)} title="Whom it belongs to">{placeText(r.owner)}</a>{/if}
                    {#if r.label !== r.name || r.email}
                      <span class="second faint small">{#if r.label !== r.name}<span class="mono" title="Config name">{r.name}</span>{/if}{#if r.email}<span>{r.email}</span>{/if}</span>
                    {/if}
                  </div>
                </div>
              </td>
              <td class="c-status">
                <div class="state">
                {#if r.state === 'off'}<span class="pill bad blocked">Blocked</span>
                {:else if r.online}<span class="pill ok">Online</span><span class="faint small when" title="Since {dateTime(r.since)}">{duration((now - new Date(r.since)) / 1000)}{place?.(r.server) ? ` · ${place(r.server)}` : ''}</span>
                {:else}<span class="pill {r.alwaysOn ? 'bad' : 'off'}" title={r.alwaysOn ? 'It should always be online' : undefined}>Offline</span><span class="faint small when" title={dateTime(r.lastSeen)}>{r.lastSeen ? relative(r.lastSeen, now) : 'never online'}</span>{/if}
                </div>
                {#if r.emergency}<span class="line bad">Emergency access, {timeLeft(r.emergency.until)} left</span>
                {:else if r.refused && !r.online}<span class="line warn">Tries to connect, refused</span>{/if}
              </td>
              <td class={{ 'c-addr': true, mono: true, none: !r.address }}>{r.address || '–'}</td>
              <td class={{ 'c-traffic': true, none: !r.traffic }}>
                <span class="nowrap">{r.traffic ? bytes(r.traffic) : '–'}</span>
                {#if r.traffic}<span class="meter" aria-hidden="true"><i style="width: {(r.traffic / most) * 100}%"></i></span>{/if}
              </td>
              <td class="c-valid">
                {#if !r.until}<span class="faint">no end</span>
                {:else}
                  <span class="nowrap">{date(r.until)}</span>
                  {#if r.state === 'expired'}<span class="line bad">Ended {relative(r.until, now)}</span>
                  {:else if r.state === 'expiring'}<span class="line warn">Ends {relative(r.until, now)}</span>{/if}
                {/if}
              </td>
              <td class="actions">{@render actions(r)}<a class="btn small keep details" href={clientPage(r.name)} aria-label="Details of {r.label}">Details</a></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <Pager bind:page bind:size info={shown} label="Pages of clients" />
  {/if}
</section>

<style>
  .toolbar { display: flex; flex-wrap: wrap; gap: var(--space-3); align-items: center; justify-content: space-between; margin-bottom: var(--space-3); }
  .tabs { display: flex; flex-wrap: wrap; gap: 2px; }
  .tabs button { display: inline-flex; align-items: center; gap: 6px; height: 32px; padding: 0 var(--space-3); border: 0; border-radius: var(--radius-s); background: transparent; color: var(--ink-2); font: inherit; font-weight: 500; cursor: pointer; }
  .tabs button:hover { color: var(--ink); background: var(--sunken); }
  .tabs button[aria-selected='true'] { color: var(--ink); background: var(--surface); box-shadow: inset 0 0 0 1px var(--line); }
  .count { font-size: 12px; color: var(--ink-3); }
  .find { display: flex; align-items: center; gap: var(--space-3); }
  .search { width: 220px; }
  .sort { display: none; gap: var(--space-2); }
  .by { display: inline-flex; align-items: center; gap: 4px; padding: 0; border: 0; background: none; color: inherit; font: inherit; letter-spacing: inherit; cursor: pointer; }
  .by:hover { color: var(--ink); }
  .arrow { font-style: normal; opacity: 0; }
  .by:hover .arrow { opacity: 0.5; }
  .by .arrow.on { opacity: 1; color: var(--accent); }
  .details { margin-left: var(--space-2); border-color: transparent; background: var(--accent-soft); color: var(--accent); }
  .details:hover { border-color: var(--accent); }

  tbody tr { cursor: pointer; }
  th:first-child, td:first-child { padding-left: var(--space-4); }
  td:last-child { padding-right: var(--space-4); }
  .sel { width: 36px; padding-right: 0; }
  .sel input { height: auto; }
  .client { display: flex; align-items: center; gap: var(--space-3); min-width: 0; }
  .avatar { position: relative; flex: none; display: grid; place-items: center; width: 34px; height: 34px; border-radius: 50%; background: var(--sunken); color: var(--ink-2); font-weight: 600; }
  .avatar.on { background: var(--accent-soft); color: var(--accent); }
  .avatar::after { content: ''; position: absolute; right: -1px; bottom: -1px; width: 11px; height: 11px; border: 2px solid var(--surface); border-radius: 50%; background: var(--ink-3); }
  .avatar.on::after { background: var(--ok); }
  .names { min-width: 0; }
  .client-link { font-weight: 500; overflow-wrap: anywhere; }
  .second { display: flex; flex-wrap: wrap; gap: 0 var(--space-3); }
  .bell { margin-left: 4px; font-size: 12px; cursor: help; }
  .state { display: flex; flex-wrap: wrap; align-items: center; gap: 2px var(--space-2); }
  .tag { margin-left: 6px; padding: 0 6px; border: 1px solid var(--line); border-radius: 5px; color: var(--ink-2); font-size: 11px; white-space: nowrap; }
  .owner { border-color: transparent; background: var(--accent-soft); color: var(--accent); text-decoration: none; }
  .owner:hover { text-decoration: underline; }
  .when { white-space: nowrap; }
  .line { display: block; margin-top: 2px; font-size: 12px; font-weight: 600; }
  .line.bad { color: var(--bad); }
  .line.warn { color: var(--warn); }
  .c-traffic { min-width: 96px; }
  .meter { display: block; width: 84px; height: 4px; margin-top: 4px; border-radius: 2px; background: var(--sunken); overflow: hidden; }
  .meter i { display: block; height: 100%; min-width: 2px; background: var(--accent); }
  .nowrap { white-space: nowrap; }
  .dim .c-name, .dim .c-addr, .dim .c-traffic, .dim .c-valid { opacity: 0.6; }
  tr.emergency td { background: var(--bad-soft); }
  tr.picked td { background: color-mix(in srgb, var(--accent-soft) 60%, transparent); }
  .actions { text-align: right; white-space: nowrap; }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }

  /* Phones: a card per client */
  @media (max-width: 760px) {
    .find { flex-wrap: wrap; width: 100%; }
    .search { flex: 1 1 100%; width: auto; }
    .sort { display: flex; width: 100%; }
    .sort select { flex: 1; }
    thead { display: none; }
    tbody tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; grid-template-areas: 'name act' 'status status' 'valid valid' 'addr traffic'; gap: 6px var(--space-3); padding: var(--space-3) var(--space-4); border-bottom: 1px solid var(--line); }
    tbody tr:last-child { border-bottom: 0; }
    tbody td, tbody td:first-child, tbody td:last-child { display: block; padding: 0; border: 0; }
    tbody tr:hover td { background: none; }
    tr.emergency { background: var(--bad-soft); }
    .sel { grid-area: sel; width: auto; }
    .c-name { grid-area: name; }
    .c-status { grid-area: status; }
    .c-addr { grid-area: addr; font-size: var(--step--1); color: var(--ink-2); }
    .c-traffic { grid-area: traffic; min-width: 0; text-align: right; font-size: var(--step--1); }
    .meter { display: none; }
    .c-valid { display: none; }
    tbody tr.selecting { grid-template-columns: 24px minmax(0, 1fr) auto; grid-template-areas: 'sel name act' 'sel status status' 'sel valid valid' 'sel addr traffic'; }
    tbody td.none { display: none; }
    .c-valid:has(.line) { display: flex; gap: var(--space-2); align-items: baseline; grid-area: valid; font-size: var(--step--1); }
    .actions { grid-area: act; }
  }
</style>

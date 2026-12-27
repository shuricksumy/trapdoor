<script module>
  // The chosen period stays while you move between pages; a reload starts at this month.
  let chosen = 'this_month';
</script>

<script>
  // Home: every server on every node at a glance, and what needs attention
  // anywhere. A card opens that server's own pages.
  import { onMount } from 'svelte';
  import { api } from '../lib/api.js';
  import { navigate, selectServer, servers, settings, summaries, emergencies } from '../lib/state.svelte.js';
  import { bytes } from '../lib/format.js';
  import ConnectionsMap from '../lib/ConnectionsMap.svelte';
  import { machines, nodeOf, typeNames } from '../lib/location.js';
  import { serverState, totals, bars, attention, periods, cardColumns } from '../lib/home.js';

  let backups = $state(null);
  let about = $state({}); // node → what it is for
  onMount(() => {
    api('/node-descriptions').then((m) => (about = m), () => {});
    api('/backups').then((b) => (backups = b), () => {});
  });

  // Traffic of the chosen period, read again whenever the servers' numbers are.
  let period = $state(chosen);
  let traffic = $state(null); // { key, total, servers, … }: key = the period it is for
  let trafficError = $state('');
  $effect(() => {
    void summaries.list;
    const key = period;
    const ctl = new AbortController();
    api('/traffic?preset=' + key, { signal: ctl.signal }).then(
      (t) => {
        traffic = { ...t, key };
        trafficError = '';
      },
      (e) => e.name !== 'AbortError' && (trafficError = e.message),
    );
    return () => ctl.abort();
  });
  const pick = (key) => (period = chosen = key);
  const when = $derived(periods.find((p) => p.key === (traffic?.key ?? period)).in);
  const usage = (n) => (traffic ? bytes(n) : '–');
  const none = { download: 0, upload: 0, series: [] };

  const list = $derived(summaries.list ?? []);
  const sum = $derived(totals(list));
  const issues = $derived(attention(list, { hosts: servers.hosts, own: nodeOf(''), backups, warnDays: settings.expiryWarnDays }));
  const issuesOf = (id) => issues.filter((i) => i.server === id);
  const nodes = $derived(machines().flatMap((m) => m.nodes));
  const groups = $derived(nodes.map((n) => ({ node: n, items: list.filter((s) => (s.host ?? '') === n.key) })));
  const nodeCount = $derived(nodes.length);

  function open(id, path = '/overview') {
    if (id) selectServer(id);
    navigate(path);
  }

  // The cards fill the width: at most four in a row, none narrower than 230px.
  let width = $state(0);
  const sizeOf = (g) => Math.max(1, g.items.length);
  const cols = $derived(cardColumns(groups.map(sizeOf), Math.min(4, Math.max(1, Math.floor((width + 16) / 246)))));
</script>

<header class="page-head">
  <h1>Home</h1>
  <p class="muted">
    {sum.servers} servers on {nodeCount} {nodeCount === 1 ? 'node' : 'nodes'}{#if summaries.list}, {sum.running} running{/if}. Pick one to see its clients and settings.
  </p>
</header>

{#if summaries.error && !summaries.list}
  <div class="banner bad" role="alert">The servers cannot be read: {summaries.error}</div>
{/if}

{#if trafficError}<div class="banner bad" role="alert">The traffic cannot be read: {trafficError}</div>{/if}

<div class="period">
  <span class="k" id="period-label">Traffic</span>
  <div class="seg" role="radiogroup" aria-labelledby="period-label">
    {#each periods as p (p.key)}
      <button role="radio" aria-checked={period === p.key} onclick={() => pick(p.key)}>{p.label}</button>
    {/each}
  </div>
</div>

<section class="summary" aria-label="All servers">
  <div><span class="k">Connected now</span><span class="v">{summaries.list ? sum.connected : '–'}</span></div>
  <div><span class="k">Clients</span><span class="v">{summaries.list ? sum.clients : '–'}</span></div>
  <div><span class="k">Downloaded {when}</span><span class="v">{usage(traffic?.total.download)}</span></div>
  <div><span class="k">Uploaded {when}</span><span class="v">{usage(traffic?.total.upload)}</span></div>
  <div><span class="k">Total {when}</span><span class="v">{usage(traffic?.total.download + traffic?.total.upload)}</span></div>
</section>

<ConnectionsMap />

<section class="panel attention">
  <div class="panel-head"><h2>Needs attention</h2></div>
  {#if !summaries.list}
    <p class="empty">Loading…</p>
  {:else if issues.length === 0}
    <p class="empty">Nothing: every server runs, and no client ends in the next {settings.expiryWarnDays} days.</p>
  {:else}
    <ul class="list">
      {#each issues as it, i (i)}
        <li>
          <span class="dot {it.tone}" aria-hidden="true"></span>
          <span class="text">{it.text}</span>
          <button class="btn small ghost" onclick={() => open(it.server, it.path)}>Open</button>
        </li>
      {/each}
    </ul>
  {/if}
</section>

<div class="nodes" bind:clientWidth={width} style="--cols: {cols}">
{#each groups as g (g.node.key)}
  <!-- Nodes sit side by side in equal columns, one per card, and wrap. -->
  <section class="node" style="--n: {Math.min(cols, sizeOf(g))}" aria-label="{g.node.machine} › node {g.node.name}">
    <h2 class="where">
      <span class="faint">{g.node.machine}</span> › <span>node {g.node.name}</span>
      {#if about[g.node.key]}<span class="about">{about[g.node.key]}</span>{/if}
      {#if g.node.error}<span class="bad small">not answering</span>{/if}
    </h2>
    {#if g.items.length === 0}
      <p class="muted small">{g.node.error ? 'Its servers are not shown while it does not answer.' : summaries.list ? 'No servers yet.' : 'Loading…'}</p>
    {:else}
      <div class="cards">
        {#each g.items as s (s.id)}
          {@const st = serverState(s)}
          {@const t = traffic?.servers[s.id] ?? none}
          {@const slots = traffic?.slots ?? 24}
          {@const mine = issuesOf(s.id)}
          <button class="card" class:emergency={!!emergencies.map[s.id]} class:current={s.id === servers.current} onclick={() => open(s.id)}>
            <span class="top">
              <span class="dot {st.key}" title={st.label}></span>
              <strong class="name">{s.name}</strong>
              {#if mine.length}<span class="pill {mine.some((x) => x.tone === 'bad') ? 'bad' : 'warn'}" title={mine.map((x) => x.text).join('\n')}>{mine.length}</span>{/if}
            </span>
            {#if emergencies.map[s.id]}<span class="pill bad">Emergency access: {emergencies.map[s.id].label || emergencies.map[s.id].client}</span>{/if}
            <span class="type faint small">{typeNames[s.type] ?? s.type} · {st.label}</span>
            {#if s.purpose}<span class="small muted">{s.purpose}</span>{/if}
            <span class="online">
              <span class="v">{st.key === 'ok' ? s.connected : '–'}</span>
              <span class="muted small">{st.key === 'ok' ? `of ${s.clients} online` : st.label.toLowerCase()}</span>
            </span>
            <svg class="spark" viewBox="0 0 {slots} 24" preserveAspectRatio="none" aria-hidden="true">
              <line x1="0" y1="23.5" x2={slots} y2="23.5" />
              {#each bars(t.series) as b (b.x)}<rect x={b.x + 0.15} y={24 - b.h} width="0.7" height={b.h} />{/each}
            </svg>
            <span class="traffic mono small" title="To and from the clients, {when}"><span>↓{usage(t.download)} ↑{usage(t.upload)}</span><span class="sum">{usage(t.download + t.upload)} total</span></span>
          </button>
        {/each}
      </div>
    {/if}
  </section>
{/each}
</div>

<style>
  .page-head { margin-bottom: var(--space-5); }
  .page-head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-4); }

  .seg { display: flex; flex-wrap: wrap; gap: 2px; padding: 2px; background: var(--sunken); border-radius: var(--radius-s); width: fit-content; }
  .seg button {
    height: 30px;
    padding: 0 var(--space-3);
    border: 0;
    border-radius: 3px;
    background: transparent;
    color: var(--ink-2);
    font: inherit;
    font-weight: 500;
    cursor: pointer;
  }
  .seg button:hover { color: var(--ink); }
  .seg button[aria-checked='true'] { background: var(--surface); color: var(--ink); box-shadow: 0 1px 2px rgb(0 0 0 / 12%); }
  .period { display: flex; align-items: center; justify-content: flex-end; gap: var(--space-3); margin-bottom: var(--space-3); }
  .summary {
    display: grid;
    grid-template-columns: repeat(5, 1fr);
    margin-bottom: var(--space-5);
    border-top: 1px solid var(--line);
    border-bottom: 1px solid var(--line);
  }
  .summary > div { display: grid; gap: 2px; padding: var(--space-4) var(--space-4) var(--space-4) 0; }
  .summary > div + div { padding-left: var(--space-4); border-left: 1px solid var(--line); }
  .k { font-size: var(--step--1); color: var(--ink-2); }
  .v { font-size: var(--step-2); font-weight: 500; letter-spacing: -0.01em; }
  .small { font-size: var(--step--1); }

  .attention { margin-bottom: var(--space-6); }
  .list { list-style: none; margin: 0; padding: var(--space-2) var(--space-5) var(--space-3); }
  .list li { display: flex; align-items: center; gap: var(--space-3); padding: 8px 0; border-bottom: 1px solid var(--line); }
  .list li:last-child { border-bottom: 0; }
  .list .text { flex: 1; min-width: 0; overflow-wrap: anywhere; }

  .dot { flex: none; width: 9px; height: 9px; border-radius: 50%; background: var(--ink-3, var(--ink-2)); }
  .dot.ok { background: var(--ok); box-shadow: 0 0 0 3px color-mix(in srgb, var(--ok) 22%, transparent); }
  .dot.warn { background: var(--warn); }
  .dot.bad { background: var(--bad); }

  .nodes { display: grid; grid-template-columns: repeat(var(--cols), minmax(0, 1fr)); gap: var(--space-5) var(--space-4); }
  .node { grid-column: span var(--n); min-width: 0; }
  .where { display: flex; align-items: baseline; gap: var(--space-2); margin: 0 0 var(--space-3); font-size: var(--step-0); font-weight: 600; }
  .where .about { color: var(--accent); font-size: var(--step--1); font-weight: 400; }
  .where .bad { color: var(--bad); font-weight: 500; }
  .cards { display: grid; grid-template-columns: repeat(var(--n), minmax(0, 1fr)); gap: var(--space-4); }
  .card {
    display: grid;
    gap: var(--space-2);
    padding: var(--space-4);
    border: 1px solid var(--line);
    border-radius: var(--radius-m);
    background: var(--surface);
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    transition: border-color 0.15s, transform 0.15s, box-shadow 0.15s;
  }
  .card:hover, .card:focus-visible { border-color: var(--accent); box-shadow: var(--shadow); transform: translateY(-1px); }
  .card.current { border-color: color-mix(in srgb, var(--accent) 55%, var(--line)); }
  .card.emergency { border-color: var(--bad); }
  .card > .pill { justify-self: start; max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
  .top { display: flex; align-items: center; gap: var(--space-2); min-width: 0; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .top .pill { margin-left: auto; }
  .online { display: flex; align-items: baseline; gap: var(--space-2); margin-top: var(--space-1); }
  .spark { width: 100%; height: 36px; }
  .spark rect { fill: var(--accent); opacity: 0.85; }
  .spark line { stroke: var(--line); stroke-width: 1; vector-effect: non-scaling-stroke; }
  .traffic { display: grid; gap: 2px; color: var(--ink-2); }
  .sum { color: var(--ink); }

  @media (max-width: 760px) {
    .summary { grid-template-columns: 1fr 1fr; }
    .period { justify-content: space-between; }
    .summary > div:nth-child(odd) { padding-left: 0; border-left: 0; }
    .summary > div:last-child { grid-column: 1 / -1; }
    .summary > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
    .list { padding: var(--space-2) var(--space-4) var(--space-3); }
    .nodes { grid-template-columns: minmax(0, 1fr); gap: var(--space-5); }
    .node { grid-column: auto; }
    .cards { grid-template-columns: 1fr 1fr; gap: var(--space-3); }
    .card { padding: var(--space-3); }
  }
</style>

<script>
  // The servers in the header: a chip per server with its state and who is
  // online (a few servers on a wide screen), else one button that opens the
  // list grouped by machine › node. Picking one opens its Overview.
  import { navigate, selectServer, servers, summaryOf, currentServer, emergencies } from './state.svelte.js';
  import { bytes } from './format.js';
  import { machines, typeNames, where } from './location.js';
  import { serverState, chipsFit } from './home.js';

  let width = $state(typeof window === 'undefined' ? 1200 : window.innerWidth);
  let open = $state(false);
  let box = $state();

  const chips = $derived(chipsFit(servers.list.length, width));
  const groups = $derived(
    machines()
      .flatMap((m) => m.nodes)
      .map((n) => ({ node: n, items: servers.list.filter((s) => (s.host ?? '') === n.key) }))
      .filter((g) => g.items.length),
  );

  // The numbers come with Home's list; until then the state from /status.
  const info = (s) => {
    const sum = summaryOf(s.id);
    return { st: serverState(sum ?? s), sum };
  };
  const online = (sum) => (sum && ['ok', 'warn'].includes(serverState(sum).key) && sum.pki_ready ? String(sum.connected) : '');

  function pick(id) {
    open = false;
    selectServer(id);
    navigate('/overview');
  }
</script>

<svelte:window bind:innerWidth={width} />
<svelte:document onclick={(e) => open && !box?.contains(e.target) && (open = false)} onkeydown={(e) => e.key === 'Escape' && (open = false)} />

{#snippet details(s, sum, st)}
  <span class="pop-title"><strong>{s.name}</strong> · {typeNames[s.type] ?? s.type} · {st.label}</span>
  <span>{where(s)}</span>
  {#if sum}
    <span>{online(sum) ? `${sum.connected} of ${sum.clients} online · ` : ''}today ↓{bytes(sum.today_out)} ↑{bytes(sum.today_in)}</span>
  {/if}
{/snippet}

{#snippet sos()}<span class="sos" title="Emergency access is on">SOS</span>{/snippet}

{#if chips}
  <div class="chips" role="list" aria-label="Servers">
    {#each servers.list as s (s.id)}
      {@const { st, sum } = info(s)}
      <div class="chip-wrap" role="listitem">
        <button class="chip" class:active={s.id === servers.current} aria-current={s.id === servers.current ? 'true' : undefined} onclick={() => pick(s.id)}>
          <span class="dot {st.key}" aria-hidden="true"></span>
          <span class="name">{s.name}</span>
          {#if online(sum)}<span class="count" title="Connected now">{online(sum)}</span>{/if}
          {#if emergencies.map[s.id]}{@render sos()}{/if}
        </button>
        <span class="pop" role="tooltip">{@render details(s, sum, st)}</span>
      </div>
    {/each}
  </div>
{:else if servers.list.length > 1}
  {@const cur = currentServer()}
  {@const ci = cur ? info(cur) : null}
  <div class="picker" bind:this={box}>
    <button class="pick-btn" aria-haspopup="listbox" aria-expanded={open} onclick={() => (open = !open)}>
      <span class="dot {ci?.st.key ?? ''}" aria-hidden="true"></span>
      <span class="name">{cur?.name ?? 'Pick a server'}</span>
      {#if ci && online(ci.sum)}<span class="count">{online(ci.sum)}</span>{/if}
      {#if Object.keys(emergencies.map).length}{@render sos()}{/if}
      <svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true"><path d="M6 9l6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
    </button>
    {#if open}
      <div class="panel-list" role="listbox" aria-label="Servers">
        {#each groups as g (g.node.key)}
          <div class="group">{g.node.machine} › node {g.node.name}</div>
          {#each g.items as s (s.id)}
            {@const { st, sum } = info(s)}
            <button class="row" role="option" aria-selected={s.id === servers.current} class:active={s.id === servers.current} onclick={() => pick(s.id)}>
              <span class="dot {st.key}" aria-hidden="true"></span>
              <span class="row-main">
                <span class="name">{s.name} {#if emergencies.map[s.id]}{@render sos()}{/if}</span>
                <span class="faint small">{typeNames[s.type] ?? s.type} · {st.label}{online(sum) ? ` · ${sum.connected} of ${sum.clients} online` : ''}</span>
              </span>
              {#if sum}<span class="mono faint small">↓{bytes(sum.today_out)} ↑{bytes(sum.today_in)}</span>{/if}
            </button>
          {/each}
        {/each}
      </div>
    {/if}
  </div>
{/if}

<style>
  .dot { flex: none; width: 8px; height: 8px; border-radius: 50%; background: var(--ink-3); }
  .dot.ok { background: var(--ok); }
  .dot.warn { background: var(--warn); }
  .dot.bad { background: var(--bad); }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .count {
    min-width: 20px; padding: 0 6px; border-radius: 999px; background: var(--sunken);
    font-size: 12px; font-weight: 600; line-height: 18px; text-align: center; color: var(--ink-2);
  }
  .small { font-size: var(--step--1); }
  .sos { padding: 0 6px; border-radius: 999px; background: var(--bad); color: #fff; font-size: 11px; font-weight: 700; line-height: 18px; }

  .chips { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  .chip-wrap { position: relative; }
  .chip {
    display: inline-flex; align-items: center; gap: 7px; height: 32px; max-width: 240px; padding: 0 10px 0 12px;
    border: 1px solid var(--line); border-radius: 999px; background: var(--surface);
    color: var(--ink-2); font: inherit; font-size: 14px; font-weight: 500; cursor: pointer;
  }
  .chip:hover { border-color: var(--accent); color: var(--ink); }
  .chip.active { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); }
  .chip.active .count { background: var(--accent); color: var(--bg); }
  .pop {
    position: absolute; top: calc(100% + 6px); left: 0; z-index: 30; display: none; min-width: 260px;
    padding: var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-s);
    background: var(--surface); box-shadow: var(--shadow); font-size: var(--step--1); color: var(--ink-2);
    white-space: nowrap; pointer-events: none;
  }
  .chip-wrap:hover .pop, .chip-wrap:focus-within .pop { display: grid; gap: 4px; }
  .pop-title { color: var(--ink); }

  .picker { position: relative; min-width: 0; }
  .pick-btn {
    display: inline-flex; align-items: center; gap: 8px; width: 100%; height: 36px; padding: 0 var(--space-3);
    border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--surface);
    color: var(--ink); font: inherit; font-size: 14px; font-weight: 500; cursor: pointer;
  }
  .pick-btn:hover, .pick-btn[aria-expanded='true'] { border-color: var(--accent); }
  .pick-btn svg { margin-left: auto; color: var(--ink-2); }
  .panel-list {
    position: absolute; top: calc(100% + 6px); left: 0; z-index: 30; display: grid;
    width: min(420px, calc(100vw - 2 * var(--space-4))); max-height: 70vh; overflow-y: auto; padding: var(--space-2);
    border: 1px solid var(--line); border-radius: var(--radius-m); background: var(--surface); box-shadow: var(--shadow);
  }
  .group { padding: var(--space-2) var(--space-2) 4px; font-size: 12px; font-weight: 600; color: var(--ink-3); }
  .row {
    display: flex; align-items: center; gap: var(--space-3); padding: 8px var(--space-2); border: 0; border-radius: var(--radius-s);
    background: none; color: var(--ink); font: inherit; text-align: left; cursor: pointer;
  }
  .row:hover { background: var(--sunken); }
  .row.active { background: var(--accent-soft); }
  .row-main { display: grid; flex: 1; min-width: 0; }
  @media (max-width: 480px) { .row .mono { display: none; } }
</style>

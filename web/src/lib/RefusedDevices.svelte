<script>
  // Devices that are back but cannot connect, with the way to let one in.
  // Clients page; list: GET /attempts → refused.
  import { relative, dateTime } from './format.js';
  import { emergencyFor } from './state.svelte.js';
  import { clientPage } from './client.js';
  import { refusedWhy } from './emergency.js';

  let { list = [], onemergency } = $props();
  const shown = $derived(list.filter((r) => !emergencyFor(r.name)));
</script>

{#if shown.length}
  <section class="panel refused" aria-label="Back, but cannot connect">
    <div class="panel-head"><h2>Back, but cannot connect</h2></div>
    <ul>
      {#each shown as r (r.name)}
        <li>
          <a class="pill {r.revoked ? 'off' : 'bad'}" href={clientPage(r.name)} title={r.label ? `Config name: ${r.name}` : undefined}>{r.label || r.name}</a>
          <span class="why">Refused: {refusedWhy(r)}. <span class="faint">Last try <span title={dateTime(r.last)}>{relative(r.last)}</span> from <span class="mono">{r.ip}</span>.</span></span>
          <button class="btn small admin-only" onclick={() => onemergency(r)}>Emergency access</button>
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .refused { margin-bottom: var(--space-4); border-color: var(--warn); }
  ul { list-style: none; margin: 0; padding: 0 var(--space-5) var(--space-3); }
  li { display: flex; align-items: center; gap: var(--space-3); padding: 8px 0; border-bottom: 1px solid var(--line); }
  li:last-child { border-bottom: 0; }
  .pill { flex: none; }
  .why { flex: 1; min-width: 0; font-size: var(--step--1); overflow-wrap: anywhere; }
  @media (max-width: 560px) { .refused .panel-head { padding-inline: var(--space-4); } ul { padding: 0 var(--space-4) var(--space-3); } li { flex-wrap: wrap; } .why { flex-basis: 100%; order: 3; } li .btn { margin-left: auto; } }
</style>

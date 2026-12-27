<script>
  // A device's connections, then the servers it has none on, each a button to
  // add one.
  import { addClientFor, unassign } from './ownerActions.js';
  import { deviceConnections, keyOf } from './owners.js';
  import { typeNames } from './location.js';
  import ConnectionLine from './ConnectionLine.svelte';

  let { device, owner = null, page, reload } = $props();
  const list = $derived(deviceConnections(device.clients, page, typeNames));
  let busy = $state(false);
  async function takeOff(c) {
    busy = true;
    if (await unassign({ type: 'device', id: device.id }, [c])) await reload();
    busy = false;
  }
</script>

{#if list.rows.length}
  <ul>
    {#each list.rows as r (keyOf(r.c))}
      <li><ConnectionLine c={r.c} kind={owner?.kind ?? 'person'} sub={r.text}><button class="btn small ghost" disabled={busy} onclick={() => takeOff(r.c)} title="It keeps working, but no longer belongs to this device">Unassign</button></ConnectionLine></li>
    {/each}
  </ul>
{/if}
{#if list.free.length}
  <div class="free">
    <span class="faint small">{list.rows.length ? 'No connection on' : 'No connections yet on'}</span>
    {#each list.free as f (f.server.id)}
      <button class="add admin-only" title="Add a connection on {f.text}{f.server.purpose ? `: ${f.server.purpose}` : ''}" onclick={() => addClientFor(f.server, device, owner)}><span aria-hidden="true">+</span> {f.text}</button>
      <span class="readers small">{f.text}</span>
    {/each}
  </div>
{/if}

<style>
  ul { list-style: none; margin: 0; padding: 0; }
  li { padding: var(--space-3) var(--space-5); border-top: 1px solid var(--line); }
  .free { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); padding: var(--space-3) var(--space-5); border-top: 1px solid var(--line); }
  .add { height: 28px; padding: 0 10px; border: 1px dashed var(--line); border-radius: 999px; background: none; color: var(--ink-2); font: inherit; font-size: var(--step--1); cursor: pointer; }
  .add:hover { border-style: solid; border-color: var(--accent); color: var(--accent); }
  .readers { display: none; }
  :global(.readonly) .readers { display: inline; }
  @media (max-width: 760px) { li, .free { padding-inline: var(--space-4); } }
</style>

<script>
  // A device's connections by node: what each node is for, its servers, and
  // the connection there or a button to add one.
  import { readOnly } from './state.svelte.js';
  import { addClientFor, unassign } from './ownerActions.js';
  import { byNode, keyOf, serverText } from './owners.js';
  import { typeNames } from './location.js';
  import ConnectionLine from './ConnectionLine.svelte';
  import PurposeDialog from './PurposeDialog.svelte';

  let { device, owner = null, page, reload } = $props();
  const nodes = $derived(byNode(device.clients, page));
  const kind = $derived(owner?.kind ?? 'person');
  let purpose = $state();
  let busy = $state(false);
  async function takeOff(c) {
    busy = true;
    if (await unassign({ type: 'device', id: device.id }, [c])) await reload();
    busy = false;
  }
</script>

{#snippet line(c, sub = '')}
  <ConnectionLine {c} {kind} {sub}><button class="btn small ghost" disabled={busy} onclick={() => takeOff(c)} title="It keeps working, but no longer belongs to this device">Unassign</button></ConnectionLine>
{/snippet}

{#each nodes as g (g.node.host)}
  <section class="node" aria-label="Node {g.node.name}">
    <h3>
      <span class="tag">Node</span> {g.node.name}
      {#if g.node.description}<span class="why">{g.node.description}</span>
      {:else if !readOnly()}<button class="link small" onclick={() => purpose.editNode(g.node)}>What is it for?</button>{/if}
      {#if g.node.error}<span class="pill bad" title={g.node.error}>Does not answer</span>{/if}
    </h3>
    <ul>
      {#each g.servers as s (s.server.id)}
        <li>
          <div class="server">
            <span>{serverText(s.server.name, typeNames[s.server.type])}{#if s.server.stopped}<span class="faint small">{' '}(stopped)</span>{/if}</span>
            {#if s.server.purpose}<span class="small muted">{s.server.purpose}</span>{/if}
          </div>
          <div class="conns">
            {#each s.clients as c (keyOf(c))}{@render line(c)}
            {:else}
              <div class="none"><span class="faint small">No connection</span><button class="btn small admin-only" onclick={() => addClientFor(s.server, device, owner)}>Add connection</button></div>
            {/each}
          </div>
        </li>
      {/each}
      {#each g.lost as c (keyOf(c))}<li class="lost">{@render line(c, c.server)}</li>{/each}
      {#if !g.servers.length && !g.lost.length}<li class="lost faint small">{#if g.node.error}Its servers are not shown while it does not answer.{:else}<div class="none"><span>No VPN servers on this node yet.</span><a class="btn small admin-only" href="/servers/new?node={encodeURIComponent(g.node.host)}">Add a server</a></div>{/if}</li>{/if}
    </ul>
  </section>
{/each}
<PurposeDialog bind:this={purpose} onsaved={reload} />

<style>
  .node + .node { border-top: 1px solid var(--line); }
  h3 { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px var(--space-2); margin: 0; padding: var(--space-3) var(--space-5); font-size: var(--step-0); font-weight: 600; background: color-mix(in srgb, var(--sunken) 55%, transparent); }
  .tag { color: var(--ink-3); font-size: 11px; font-weight: 500; text-transform: uppercase; letter-spacing: 0.04em; }
  .why { color: var(--accent); font-weight: 400; font-size: var(--step--1); }
  .link { padding: 0; border: 0; background: none; color: var(--ink-3); font: inherit; font-size: var(--step--1); font-weight: 400; text-decoration: underline; cursor: pointer; }
  ul { list-style: none; margin: 0; padding: 0 var(--space-5); }
  li { display: grid; grid-template-columns: minmax(0, 200px) minmax(0, 1fr); align-items: center; gap: var(--space-3); padding: var(--space-2) 0; border-top: 1px solid var(--line); min-height: 48px; }
  li.lost { grid-template-columns: minmax(0, 1fr); }
  .server { display: grid; min-width: 0; overflow-wrap: anywhere; }
  .conns { display: grid; gap: var(--space-2); min-width: 0; }
  .none { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); }
  @media (max-width: 760px) {
    h3, ul { padding-inline: var(--space-4); }
    li { grid-template-columns: minmax(0, 1fr); gap: var(--space-1); }
    .server { color: var(--ink-2); font-size: var(--step--1); }
  }
</style>

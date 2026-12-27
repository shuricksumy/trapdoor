<script>
  // Beside a person, place or device: every node, what it is for, and how many
  // of these clients are connected to it.
  import { readOnly } from './state.svelte.js';
  import { byNode, nodeUse } from './owners.js';
  import PurposeDialog from './PurposeDialog.svelte';

  let { clients, page, reload } = $props();
  const nodes = $derived(byNode(clients, page));
  let purpose = $state();
</script>

<section class="panel">
  <div class="panel-head"><h2>Nodes</h2></div>
  <ul>
    {#each nodes as g (g.node.host)}
      {@const u = nodeUse(g)}
      <li>
        <div class="top"><strong>{g.node.name}</strong><span class="pill {u.tone}" title={g.node.error}>{u.label}</span></div>
        {#if g.node.description}<span class="small muted">{g.node.description}</span>
        {:else if !readOnly()}<button class="link" onclick={() => purpose.editNode(g.node)}>What is it for?</button>{/if}
        {#if !g.servers.length && !g.node.error}<a class="small admin-only" href="/servers/new?node={encodeURIComponent(g.node.host)}">No VPN servers yet: add one</a>{/if}
      </li>
    {/each}
  </ul>
</section>
<PurposeDialog bind:this={purpose} onsaved={reload} />

<style>
  ul { list-style: none; margin: 0; padding: var(--space-3) var(--space-5) var(--space-4); display: grid; gap: var(--space-3); }
  li { display: grid; justify-items: start; gap: 2px; min-width: 0; overflow-wrap: anywhere; }
  .top { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); width: 100%; }
  strong { font-weight: 500; }
  .link { padding: 0; border: 0; background: none; color: var(--ink-3); font: inherit; font-size: var(--step--1); text-decoration: underline; cursor: pointer; }
</style>

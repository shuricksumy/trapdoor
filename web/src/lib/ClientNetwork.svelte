<script>
  // A client's page: its address, what it reaches and what is behind it.
  import { clientPage } from './client.js';
  import { clientName } from './names.svelte.js';

  // nets: from networkOf (client.js); network: OpenVPN's settings of the client.
  let { nets, peer, network, disabled, onchange } = $props();
</script>

{#snippet netlist(title, list, none)}
  <div class="nets">
    <h3>{title}</h3>
    {#if list.length}
      <ul>
        {#each list as n, i (i)}
          <li>
            <span>{#if n.name}{n.name}{:else}<span class="mono">{n.nets.join(', ')}</span>{/if}{#if n.via}<span class="faint small via">behind <a class="client-link" href={clientPage(n.via)}>{clientName(n.via)}</a></span>{/if}</span>
            {#if n.name}<span class="mono faint small cidr">{#each n.nets as c (c)}<span>{c}</span>{/each}</span>{/if}
          </li>
        {/each}
      </ul>
    {:else}<p class="faint small">{none}</p>{/if}
  </div>
{/snippet}

<section class="panel">
  <div class="panel-head">
    <h2>Network</h2>
    <button class="btn small" {disabled} onclick={onchange}>Change</button>
  </div>
  <dl class="panel-body pairs">
    <div><dt>VPN address</dt><dd>{peer ? peer.address : network.static_ip ? `${network.static_ip} (fixed)` : 'automatic'}</dd></div>
    <div><dt>Internet traffic</dt><dd>{nets.internet ? 'through the VPN' : 'not through the VPN'}</dd></div>
  </dl>
  {@render netlist('→ Can reach', nets.reach, nets.internet ? 'Everything the server lets it, no networks of its own.' : 'No networks besides the VPN itself.')}
  {@render netlist('⌂ Behind this client', nets.behind, 'None: a single device, not a router.')}
  {#each network?.warnings ?? [] as w (w)}<p class="note small">{w}</p>{/each}
</section>

<style>
  .panel-head { align-items: center; }
  .nets { margin: 0 var(--space-5); padding: var(--space-3) 0; border-top: 1px solid var(--line); }
  .nets:last-child { padding-bottom: var(--space-4); }
  .nets h3 { margin: 0 0 var(--space-2); font-size: var(--step--1); font-weight: 600; }
  .nets ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
  .nets li { display: flex; justify-content: space-between; align-items: baseline; gap: var(--space-3); }
  .nets li > span { min-width: 0; overflow-wrap: anywhere; }
  .via { display: block; }
  .cidr { display: grid; flex: none; text-align: right; }
  .note { padding: 0 var(--space-5) var(--space-4); color: var(--warn); }
</style>

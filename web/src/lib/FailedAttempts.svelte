<script>
  // Connected → Failed attempts: who tried to connect to this OpenVPN server
  // and was turned away, and clients that reconnect again and again.
  import { onMount } from 'svelte';
  import { api, poll } from './api.js';
  import { dateTime, relative } from './format.js';
  import { clientPage } from './client.js';
  import { clientName, clientTitle } from './names.svelte.js';
  import { kind, split, times, looping, loopHint } from './attempts.js';
  import { paginate, savedSize } from './pager.js';
  import Pager from './Pager.svelte';

  let data = $state(null);
  let error = $state('');
  let days = $state(7);
  let all = $state(false); // unknown devices too
  let page = $state(1);
  let size = $state(savedSize());

  const groups = $derived(split(data?.failed));
  const list = $derived(all ? (data?.failed ?? []) : groups.known);
  const shown = $derived(paginate(list, page, size));

  async function load() {
    try {
      data = await api(`/attempts?days=${days}`);
      error = '';
    } catch (e) {
      error = e.message;
    }
  }
  onMount(() => poll(load, 15000));
</script>

{#each data?.loops ?? [] as l (l.name)}
  <div class="banner warn" role="status">
    <strong><a href={clientPage(l.name)} title={clientTitle(l.name)}>{clientName(l.name)}</a></strong>
    {looping(l) ? 'keeps reconnecting' : 'kept reconnecting'}: {times(l.count)} between {dateTime(l.first)} and {dateTime(l.last)}, from {l.ips.join(', ')}. {loopHint(l)}
  </div>
{/each}

<section class="panel" id="failed">
  <div class="panel-head">
    <h2>Failed attempts</h2>
    <select aria-label="Period" bind:value={days} onchange={() => { page = 1; load(); }}>
      <option value={1}>Last 24 hours</option>
      <option value={7}>Last 7 days</option>
      <option value={30}>Last 30 days</option>
      <option value={90}>Last 90 days</option>
    </select>
  </div>
  {#if error}
    <p class="empty">Failed attempts are unavailable: {error}</p>
  {:else if data?.agent_old}
    <p class="empty">This server’s node runs an older trapdoor that does not report failed attempts. Update the node to see them.</p>
  {:else if data}
    {#if list.length === 0}
      <p class="empty">No client was turned away in this period. A device that is missing here and under Connected never reached this server: check its address, port and network.</p>
    {:else}
      <div class="table-wrap">
        <table>
          <thead>
            <tr><th>Client</th><th>What happened</th><th class="wide">From</th><th class="num wide">Times</th><th class="wide">Last</th></tr>
          </thead>
          <tbody>
            {#each shown.rows as a (a.kind + a.name + a.ip)}
              {@const k = kind(a)}
              <tr>
                <td title={clientTitle(a.name)}>
                  {#if !a.name}<span class="faint">Unknown</span>{:else if a.kind === 'cert'}{a.name}{:else}<a class="client-link" href={clientPage(a.name)}>{clientName(a.name)}</a>{/if}
                </td>
                <td class="what"><span class="pill {k.tone}">{k.label}</span><span class="hint">{k.hint}</span><span class="hint narrow"><span class="mono">{a.ip}</span>, {times(a.count)}, {relative(a.last)}</span></td>
                <td class="mono faint wide">{a.ip}</td>
                <td class="num wide">{a.count.toLocaleString('en')}</td>
                <td class="wide" title={dateTime(a.last)}>{relative(a.last)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      <Pager bind:page bind:size info={shown} label="Pages of failed attempts" />
    {/if}
    {#if groups.unknown.length}
      <p class="foot small faint">
        <label class="check"><input type="checkbox" bind:checked={all} onchange={() => (page = 1)} /><span>Show unknown devices too ({groups.unknown.length}): scanners, old profiles whose key no longer fits, and apps that fail the TLS handshake</span></label>
      </p>
    {/if}
  {/if}
</section>

<style>
  .banner { margin-top: var(--space-4); }
  section { margin-top: var(--space-5); }
  .hint { display: block; margin-top: var(--space-1); font-size: 0.85em; color: var(--ink-3); white-space: normal; }
  td.wide { white-space: nowrap; }
  .narrow { display: none; }
  @media (max-width: 760px) { .wide { display: none; } .narrow { display: block; } }
  .foot { padding: var(--space-3) var(--space-3) var(--space-4); }
</style>

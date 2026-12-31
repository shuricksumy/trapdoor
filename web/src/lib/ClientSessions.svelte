<script>
  // A client's page: its last connections.
  import { bytes, dateTime, duration } from './format.js';
  import { ipOf, moment } from './client.js';

  let { at, sessions } = $props();
  const recent = $derived(sessions.slice(0, 8));
</script>

<section class="panel">
  <div class="panel-head">
    <h2>Last connections</h2>
    {#if sessions.length > recent.length}<a class="small" href="/uptime?name={at}">All connections</a>{/if}
  </div>
  {#if recent.length === 0}
    <p class="empty">No connections in the last 30 days.</p>
  {:else}
    <div class="table-wrap">
      <table>
        <thead><tr><th>Connected</th><th>For</th><th class="hide-s">From</th><th class="num">Down</th><th class="num">Up</th></tr></thead>
        <tbody>
          {#each recent as s (s.connected_at + s.real_address)}
            <tr>
              <td class="nowrap" title={dateTime(s.connected_at)}>{moment(s.connected_at)}</td>
              <td class="nowrap">{duration(s.duration_seconds)}{#if !s.disconnected_at}<span class="pill ok now">now</span>{/if}</td>
              <td class="mono faint hide-s">{ipOf(s.real_address)}</td>
              <td class="num nowrap">{bytes(s.download)}</td>
              <td class="num nowrap">{bytes(s.upload)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

<style>
  .panel-head { align-items: center; }
  .table-wrap { padding: var(--space-2) var(--space-3) var(--space-2); }
  .nowrap { white-space: nowrap; }
  .now { margin-left: var(--space-2); }

  @media (max-width: 760px) {
    .hide-s, .now { display: none; }
    th, td { padding-inline: 6px; font-size: var(--step--1); }
  }
</style>

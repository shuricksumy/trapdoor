<script>
  // The last runs of a client script; each opens to its output.
  import { dateTime, relative } from './format.js';

  let { runs } = $props();
  const event = { online: '🟢 online', offline: '🔴 offline', test: '🧪 test' };
</script>

{#if !runs.length}
  <p class="muted small">It has not run yet. Press Test, or wait for a client to connect.</p>
{:else}
  <ul>
    {#each runs as r (r.id)}
      <li>
        <details>
          <summary>
            <span class={['dot', r.ok ? 'ok' : 'bad']} title={r.ok ? 'OK' : 'Failed'}></span>
            <span class="what"><strong>{r.client}</strong> <span class="small">{event[r.event] ?? r.event}</span></span>
            <span class="when faint small" title={dateTime(r.time)}>{relative(r.time)} · {r.millis < 1000 ? `${r.millis} ms` : `${(r.millis / 1000).toFixed(1)} s`}</span>
          </summary>
          {#if r.error}<p class="error small">{r.error}</p>{/if}
          <pre>{r.output || '(no output)'}</pre>
        </details>
      </li>
    {/each}
  </ul>
{/if}

<style>
  ul { list-style: none; margin: 0; padding: 0; max-height: 380px; overflow-y: auto; }
  li + li { border-top: 1px solid var(--line); }
  summary { display: flex; align-items: center; gap: var(--space-2); padding: var(--space-2) 2px; cursor: pointer; list-style: none; }
  summary::-webkit-details-marker { display: none; }
  summary:hover strong { text-decoration: underline; }
  .what { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .what strong { font-weight: 500; }
  .when { flex: none; }
  .dot { flex: none; width: 9px; height: 9px; border-radius: 50%; background: var(--ok); }
  .dot.bad { border-radius: 2px; background: var(--bad); }
  .error { color: var(--bad); padding-bottom: var(--space-1); }
  pre { margin: 0 0 var(--space-3); padding: var(--space-2) var(--space-3); max-height: 220px; overflow: auto; border-radius: var(--radius-s); background: var(--sunken); font-family: var(--mono); font-size: 12.5px; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>

<script>
  // Clients → More → Check this client: why a device cannot connect, or
  // cannot reach an address, step by step.
  import { api } from './api.js';
  import Dialog from './Dialog.svelte';
  import { checkQuery, MARKS } from './check.js';
  import { clientName } from './names.svelte.js';

  let { open = $bindable(false), name = '', label = '' } = $props();
  let target = $state('');
  let port = $state('');
  let result = $state(null);
  let error = $state('');
  let busy = $state(false);

  async function run() {
    const q = checkQuery(target, port);
    if (q.error) {
      error = q.error;
      return;
    }
    busy = true;
    error = '';
    try {
      result = await api(`/check/${encodeURIComponent(name)}${q.query}`);
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  let last = '';
  $effect(() => {
    if (open && name && last !== name) {
      last = name;
      target = '';
      port = '';
      result = null;
      run();
    }
    if (!open) last = '';
  });
</script>

<Dialog bind:open title="Check {label || clientName(name)}">
  <form class="target" onsubmit={(e) => { e.preventDefault(); run(); }}>
    <label class="addr">
      <span class="small muted">An address it should reach (optional)</span>
      <input bind:value={target} placeholder="192.168.1.20" inputmode="decimal" autocomplete="off" />
    </label>
    <label class="port">
      <span class="small muted">Port</span>
      <input bind:value={port} placeholder="any" inputmode="numeric" autocomplete="off" />
    </label>
    <button class="btn" disabled={busy}>{busy ? 'Checking…' : 'Check'}</button>
  </form>
  {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
  {#if result}
    <div class="banner {result.status === 'ok' ? 'ok' : result.status}" role="status" aria-live="polite">{result.answer}</div>
    <ol class="steps">
      {#each result.steps as s, i (i)}
        <li class={s.status}>
          <span class="mark" title={MARKS[s.status]?.label} aria-label={MARKS[s.status]?.label}>{MARKS[s.status]?.mark}</span>
          <div>
            <strong>{s.title}</strong>
            <p>{s.text}</p>
            {#if s.fix}<a class="small" href={s.fix.path} onclick={() => (open = false)}>{s.fix.label}</a>{/if}
          </div>
        </li>
      {/each}
    </ol>
    <p class="small faint">From what the server knows and sees. The device's own side (its network, its settings) cannot be checked from here.</p>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Close</button>
  {/snippet}
</Dialog>

<style>
  .target { display: flex; gap: var(--space-2); align-items: end; flex-wrap: wrap; }
  .target label { display: grid; gap: var(--space-1); }
  .addr { flex: 1 1 12rem; }
  .port { width: 6rem; }
  .steps { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-3); }
  .steps li { display: grid; grid-template-columns: 1.6rem 1fr; gap: var(--space-2); align-items: start; }
  .steps p { margin: 2px 0 0; color: var(--ink-2); }
  .mark { display: grid; place-items: center; width: 1.4rem; height: 1.4rem; border-radius: 50%; font-size: 0.8rem; font-weight: 700; background: var(--sunken); color: var(--ink-3); }
  .ok .mark { color: var(--ok); background: var(--ok-soft); }
  .warn .mark { color: var(--warn); background: var(--warn-soft); }
  .bad .mark { color: var(--bad); background: var(--bad-soft); }
</style>

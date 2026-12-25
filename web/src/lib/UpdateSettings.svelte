<script>
  // Whether trapdoor looks for newer releases.
  import Fold from './Fold.svelte';
  import { api } from './api.js';
  import { settings, toast } from './state.svelte.js';

  let info = $state(null);
  let error = $state('');
  let saving = $state(false);
  $effect(() => {
    api('/updates').then((i) => (info = i), (e) => (error = e.message));
  });

  async function set(enabled) {
    saving = true;
    try {
      info = await api('/updates', { method: 'PUT', body: { enabled } });
      settings.update = info.update ?? null;
      toast(enabled ? 'Trapdoor looks for newer releases once a day.' : 'Trapdoor no longer looks for newer releases.');
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      saving = false;
    }
  }
  const fmt = (t) => new Date(t).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
  const summary = $derived(!info ? '' : !info.enabled ? 'off' : info.update ? `${info.update.version} is out` : 'on');
</script>

<Fold id="updates" title="New releases" {summary}>
  {#if error}
    <div class="panel-body"><div class="banner bad" role="alert">Could not load the setting: {error}</div></div>
  {:else if !info}
    <p class="panel-body muted">Loading…</p>
  {:else}
    <div class="panel-body body">
      <p class="muted small">
        Once a day trapdoor asks GitHub for its latest release and shows a notice on the Admin pages when a newer one is out.
        The request says nothing about your setup, and nothing is downloaded or installed.
      </p>
      <label class="check">
        <input type="checkbox" checked={info.enabled} disabled={saving || !info.available} onchange={(e) => set(e.currentTarget.checked)} />
        <span>Tell me when a newer release is out</span>
      </label>
      {#if !info.available}
        <p class="muted small">Turned off with <code>TD_UPDATE_CHECK=off</code>.</p>
      {:else if info.enabled}
        <p class="muted small">
          {#if info.error}The last check ({fmt(info.checked)}) failed: {info.error}. It is tried again tomorrow.
          {:else if info.checked}Last checked {fmt(info.checked)}: the latest release is {info.latest}.
          {:else}Not checked yet.{/if}
        </p>
      {/if}
    </div>
  {/if}
</Fold>

<style>
  .body { display: grid; gap: var(--space-3); }
  .check { display: flex; gap: var(--space-2); align-items: center; }
</style>

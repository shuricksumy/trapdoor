<script>
  import Fold from './Fold.svelte';
  import Dialog from './Dialog.svelte';
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { deletes, keepChoices, keepLabel } from './retention.js';

  // How long sessions (with the clients' addresses), traffic per client and
  // connection attempts are kept; older ones are deleted daily.
  let info = $state(null);
  let loadError = $state('');
  let days = $state(0); // the choice in the form
  let preview = $state(null); // what `days` deletes now
  let saving = $state(false);
  let confirming = $state(false);

  async function load() {
    try {
      info = await api('/history/retention');
      days = info.days;
      preview = null;
      loadError = '';
    } catch (e) {
      loadError = e.message;
    }
  }
  $effect(() => {
    load();
  });

  // The preview for a new choice.
  let seq = 0;
  $effect(() => {
    const d = Number(days);
    if (!info || d === info.days || d === 0) {
      preview = null;
      return;
    }
    const n = ++seq;
    api(`/history/retention?days=${d}`)
      .then((r) => n === seq && (preview = r.older ?? null))
      .catch(() => n === seq && (preview = null));
  });

  const changed = $derived(!!info && Number(days) !== info.days);
  const gone = $derived(deletes(preview));
  const fmt = (t) => new Date(t).toLocaleDateString([], { dateStyle: 'medium' });

  function submit(e) {
    e.preventDefault();
    if (gone) confirming = true;
    else save();
  }

  async function save() {
    confirming = false;
    saving = true;
    try {
      const r = await api('/history/retention', { method: 'PUT', body: { days: Number(days) } });
      const n = deletes(r.deleted);
      toast(r.days ? `Kept for ${keepLabel(r.days).toLowerCase()}${n ? `; deleted ${n}` : ''}.` : 'Connection history is kept forever.');
      await load();
    } catch (err) {
      toast(err.message, 'bad');
    } finally {
      saving = false;
    }
  }

  const summary = $derived(info ? (info.days ? `${keepLabel(info.days).toLowerCase()}, older is deleted daily` : 'forever') : '');
</script>

<Fold id="history-keep" title="Keep connection history" summary={summary}>
  {#if loadError}
    <div class="panel-body"><div class="banner bad" role="alert">Could not load the setting: {loadError}</div></div>
  {:else if !info}
    <p class="panel-body muted">Loading…</p>
  {:else}
    <form class="panel-body body" onsubmit={submit}>
      <p class="muted small">
        Sessions with the clients' addresses, traffic per client and hour, and failed connection attempts. Older ones are
        deleted once a day; clients still connected keep their open session. Under privacy rules such as the GDPR, keep them
        only as long as you need them. The audit log is kept for two years either way.
        {#if info.oldest}The history starts {fmt(info.oldest)}.{/if}
      </p>
      <div class="row">
        <label class="field">
          <span>Keep for</span>
          <select bind:value={days}>
            {#each keepChoices(info.days) as [d, label] (d)}<option value={d}>{label}</option>{/each}
          </select>
        </label>
        <button class="btn primary" type="submit" disabled={saving || !changed}>{saving ? 'Saving…' : 'Save'}</button>
      </div>
      {#if changed && gone}
        <div class="banner warn" role="status">Saving deletes {gone} now. This cannot be undone (a backup can bring it back).</div>
      {:else if changed && preview}
        <p class="muted small">Nothing is older than that yet.</p>
      {/if}
    </form>
  {/if}
</Fold>

<Dialog bind:open={confirming} title="Delete older history?">
  <p>Keeping it for {keepLabel(Number(days)).toLowerCase()} deletes {gone} now, and older history every day from now on.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (confirming = false)}>Cancel</button>
    <button class="btn danger solid" onclick={save}>Delete and save</button>
  {/snippet}
</Dialog>

<style>
  .body { display: grid; gap: var(--space-4); }
  .row { display: flex; gap: var(--space-3); align-items: end; flex-wrap: wrap; }
  .row .field { min-width: 200px; }
</style>

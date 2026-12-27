<script>
  // What a server is for, in a few words.
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import Dialog from './Dialog.svelte';

  let { onsaved = () => {} } = $props();
  let open = $state(false);
  let server = $state(null);
  let value = $state('');
  let busy = $state(false);
  export function edit(s) {
    server = s;
    value = s.purpose ?? '';
    open = true;
  }
  async function save(e) {
    e.preventDefault();
    busy = true;
    try {
      await api(`/servers/${encodeURIComponent(server.id)}/purpose`, { method: 'PUT', body: { purpose: value } });
      toast('Saved.');
      open = false;
      onsaved();
    } catch (err) {
      toast(err.message, 'bad');
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open title="What is {server?.name} for?">
  <form id="purpose" onsubmit={save}>
    <label class="field">
      <span>Purpose</span>
      <input bind:value maxlength="80" autocomplete="off" placeholder="e.g. Reach home, or Private internet abroad" />
      <span class="hint">Shown next to its connections under People & places, and in the emails with profiles. Empty: none.</span>
    </label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form="purpose" type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

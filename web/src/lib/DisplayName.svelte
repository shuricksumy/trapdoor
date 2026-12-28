<script>
  // Readable name of an OpenVPN client ("Anna's phone"); the certificate name
  // stays the login.
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), name = '', notes = '', onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let value = $state('');
  let busy = $state(false);
  let error = $state('');
  let was = false;
  $effect(() => {
    if (open && !was) {
      value = notes;
      error = '';
    }
    was = open;
  });

  async function save(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await api(`/certs/${encodeURIComponent(name)}/notes`, { method: 'PUT', body: { notes: value.trim() } });
      open = false;
      toast(value.trim() ? `Renamed ${name} to “${value.trim()}”.` : `Removed the display name of ${name}.`);
      onsaved();
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open title="Display name">
  <form id={formId} class="form" onsubmit={save}>
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
    <label class="field">
      <span>Display name of <span class="mono">{name}</span></span>
      <input bind:value placeholder="e.g. Alice's phone" maxlength="200" autocomplete="off" />
      <span class="hint">Shown in the list instead of the login. The login stays {name}; profiles keep working. Leave empty to show the login.</span>
    </label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: var(--space-4); }
</style>

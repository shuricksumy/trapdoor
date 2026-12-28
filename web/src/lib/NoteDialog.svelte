<script>
  // An admin's note about a client (any VPN type): where the device is, how
  // to reach it.
  import { setInfo } from './clientActions.js';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), name = '', label = '', note = '', onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let value = $state('');
  let busy = $state(false);
  let was = false;
  $effect(() => {
    if (open && !was) value = note;
    was = open;
  });

  async function save(e) {
    e.preventDefault();
    busy = true;
    const r = await setInfo(name, { note: value }, value.trim() ? 'Note saved.' : 'Note removed.');
    busy = false;
    if (!r) return;
    open = false;
    onsaved(r);
  }
</script>

<Dialog bind:open title="Note about {label || name}">
  <form id={formId} class="form" onsubmit={save}>
    <label class="field">
      <span>Note</span>
      <textarea bind:value rows="7" maxlength="2000" placeholder={'e.g. Raspberry Pi in the attic.\nSSH on port 22, web page on port 80.'}></textarea>
      <span class="hint">Every admin sees it, also read-only ones, so no passwords here. The client list's search finds it.</span>
    </label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; }
  textarea { width: 100%; resize: vertical; line-height: 1.5; }
</style>

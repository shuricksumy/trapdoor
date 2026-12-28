<script>
  // What a server or a node is for, in a few words: edit(server), editNode(node).
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import Dialog from './Dialog.svelte';

  let { onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let open = $state(false);
  let of = $state({ name: '', node: null, server: null });
  let value = $state('');
  let busy = $state(false);
  export function edit(server) {
    of = { name: server.name, node: null, server: server.id };
    value = server.purpose ?? '';
    open = true;
  }
  /** node: { host ('' = the own one), name, description }. */
  export function editNode(node) {
    of = { name: `node ${node.name}`, node: node.host, server: null };
    value = node.description ?? '';
    open = true;
  }
  async function save(e) {
    e.preventDefault();
    busy = true;
    try {
      if (of.server !== null) await api(`/servers/${encodeURIComponent(of.server)}/purpose`, { method: 'PUT', body: { purpose: value } });
      else await api('/node-descriptions', { method: 'PUT', body: { node: of.node, description: value } });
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

<Dialog bind:open title="What is {of.name} for?">
  <form id={formId} onsubmit={save}>
    <label class="field">
      <span>Description</span>
      <input bind:value maxlength="80" autocomplete="off" placeholder="e.g. Reach home, or Private internet abroad" />
      <span class="hint">{of.server !== null ? 'Shown next to its connections under People & places, on Home, and in the emails with profiles.' : 'Shown with each device under People & places, on Home and on the Nodes page.'} Empty: none.</span>
    </label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

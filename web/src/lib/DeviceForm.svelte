<script>
  // Add or change a device. give: connections put on a new one right away.
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { assign } from './ownerActions.js';
  import Dialog from './Dialog.svelte';
  import TargetPicker from './TargetPicker.svelte';

  let { owners = [], onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let open = $state(false);
  let device = $state(null); // null: a new one
  let give = $state([]);
  let form = $state({ name: '', comment: '', owner: '0' });
  let busy = $state(false);
  let error = $state('');

  export function create(ownerID = 0, clients = []) {
    device = null;
    give = clients;
    form = { name: '', comment: '', owner: String(ownerID) };
    error = '';
    open = true;
  }
  export function edit(d) {
    device = d;
    give = [];
    form = { name: d.name, comment: d.comment, owner: String(d.owner_id) };
    error = '';
    open = true;
  }
  const items = $derived([
    { value: '0', label: 'Nobody' },
    ...owners.filter((o) => o.kind === 'person').map((o) => ({ value: String(o.id), label: o.name, sub: o.email, group: 'People' })),
    ...owners.filter((o) => o.kind === 'place').map((o) => ({ value: String(o.id), label: o.name, sub: o.email, group: 'Places' })),
  ]);

  async function save(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const d = await api(device ? `/devices/${device.id}` : '/devices', { method: device ? 'PUT' : 'POST', body: { name: form.name, comment: form.comment, owner_id: Number(form.owner) } });
      if (give.length) await assign({ type: 'device', ...d }, give);
      else toast(device ? 'Saved.' : `Added ${d.name}.`);
      open = false;
      onsaved(d, !device);
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open title={device ? `Edit ${device.name}` : 'Add a device'}>
  <form id={formId} class="form" onsubmit={save}>
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
    <label class="field">
      <span>Device name</span>
      <input bind:value={form.name} maxlength="64" required autocomplete="off" placeholder="e.g. iPhone, or Router in the hall" />
    </label>
    <label class="field">
      <span>Comment (optional)</span>
      <textarea bind:value={form.comment} rows="2" maxlength="2000" placeholder="e.g. Raspberry Pi in the attic, 192.168.50.10"></textarea>
      <span class="hint">Every admin sees it, also read-only ones, so no passwords here.</span>
    </label>
    <div class="field"><span>Belongs to</span><TargetPicker {items} bind:value={form.owner} placeholder="Search people and places" label="Belongs to" /></div>
    {#if give.length}<p class="small muted">Gets {give.length === 1 ? '1 connection' : `${give.length} connections`} right away.</p>{/if}
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy || !form.name.trim()}>{busy ? 'Saving…' : device ? 'Save' : 'Add'}</button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: var(--space-4); min-width: 0; }
  .field { min-width: 0; }
  textarea { width: 100%; padding: var(--space-2) var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--surface); color: var(--ink); font: inherit; resize: vertical; line-height: 1.5; }
</style>

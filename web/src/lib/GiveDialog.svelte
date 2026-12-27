<script>
  // Where connections belong: on a device, or with a person or place without
  // one. give(clients, page?, now?) opens it; now: { type, id } they have now.
  import { api } from './api.js';
  import { assign, unassign } from './ownerActions.js';
  import { labelOf } from './owners.js';
  import DeviceForm from './DeviceForm.svelte';
  import Dialog from './Dialog.svelte';
  import OwnerForm from './OwnerForm.svelte';
  import TargetPicker from './TargetPicker.svelte';

  let { onsaved = () => {} } = $props();
  let open = $state(false);
  let clients = $state([]);
  let page = $state(null);
  let now = $state(null);
  let pick = $state('');
  let busy = $state(false);
  let deviceForm = $state();
  let ownerForm = $state();
  const was = $derived(now ? `${now.type}:${now.id}` : '');

  export function give(list, data = null, current = null) {
    clients = list;
    page = data;
    now = current;
    pick = current ? `${current.type}:${current.id}` : '';
    open = true;
    if (!data) api('/owners').then((p) => (page = p), () => (page = { owners: [], devices: [] }));
  }
  const nameOf = $derived(new Map(page?.owners.map((o) => [o.id, o.name])));
  const items = $derived(!page ? [] : [
    ...(now ? [{ value: '', label: 'Nobody' }] : []),
    ...page.devices.map((d) => ({ value: `device:${d.id}`, label: d.name, sub: nameOf.get(d.owner_id) ?? 'Belongs to nobody', group: 'Devices' })),
    ...page.owners.filter((o) => o.kind === 'person').map((o) => ({ value: `owner:${o.id}`, label: o.name, group: 'People, without a device' })),
    ...page.owners.filter((o) => o.kind === 'place').map((o) => ({ value: `owner:${o.id}`, label: o.name, group: 'Places, without a device' })),
  ]);

  async function save() {
    busy = true;
    const [type, id] = pick.split(':');
    const x = (type === 'device' ? page.devices : page.owners).find((o) => String(o.id) === id);
    if (pick ? await assign({ type, id, name: x.name }, clients) : await unassign(now, clients)) {
      open = false;
      onsaved();
    }
    busy = false;
  }
</script>

<Dialog bind:open title={clients.length === 1 ? `Where does ${labelOf(clients[0])} belong?` : `Where do ${clients.length} connections belong?`}>
  {#if page}<TargetPicker {items} bind:value={pick} placeholder="Search devices, people and places" label="Belongs to" />{:else}<p class="muted">Loading…</p>{/if}
  <div class="new">
    <button class="btn small" onclick={() => { open = false; deviceForm.create(0, clients); }}>New device</button>
    <button class="btn small" onclick={() => { open = false; ownerForm.create('person', {}, clients); }}>New person or place</button>
  </div>
  <p class="small muted">Nothing changes for the device itself: it only groups the connections.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" disabled={busy || !page || pick === was} onclick={save}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>
<DeviceForm bind:this={deviceForm} owners={page?.owners ?? []} onsaved={() => onsaved()} />
<OwnerForm bind:this={ownerForm} onsaved={() => onsaved()} />

<style>
  .new { display: flex; flex-wrap: wrap; gap: var(--space-2); }
</style>

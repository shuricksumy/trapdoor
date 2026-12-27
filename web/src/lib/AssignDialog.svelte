<script>
  // Add existing connections to a target (a device, or a person or place
  // directly; its kind: person or place): from those that belong to nobody,
  // or, when asked, from others.
  import { assign } from './ownerActions.js';
  import { keyOf } from './owners.js';
  import ConnectionPicker from './ConnectionPicker.svelte';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), target, page, onsaved = () => {} } = $props();
  let chosen = $state(new Set());
  let others = $state(false);
  let always = $state(false);
  let busy = $state(false);
  $effect(() => {
    if (!open) return;
    chosen = new Set();
    others = false;
    always = false;
  });
  const place = $derived(target.kind === 'place');
  // Everywhere else: connection → { c, where }.
  const taken = $derived.by(() => {
    const m = new Map();
    const put = (c, where) => c.state !== 'missing' && c.state !== 'unknown' && !m.has(keyOf(c)) && m.set(keyOf(c), { c, where });
    for (const d of page.devices) if (target.type !== 'device' || d.id !== target.id) for (const c of d.clients) put(c, d.name);
    for (const o of page.owners) if (target.type !== 'owner' || o.id !== target.id) for (const c of o.clients) if (!c.device) put(c, o.name);
    return m;
  });
  const list = $derived(others ? [...page.free, ...[...taken.values()].map((x) => x.c)] : page.free);
  const picked = $derived(list.filter((c) => chosen.has(keyOf(c))));

  async function save() {
    busy = true;
    if (await assign(target, picked, { alwaysOn: place && always })) {
      open = false;
      onsaved();
    }
    busy = false;
  }
</script>

<Dialog bind:open title="Add connections to {target.name}" wide>
  {#if list.length}
    <ConnectionPicker {list} servers={page.servers} bind:chosen ownerOf={(c) => (taken.has(keyOf(c)) ? `Now with ${taken.get(keyOf(c)).where}: moves here` : '')} />
  {:else}
    <p class="muted">Every connection is assigned already.</p>
  {/if}
  {#if taken.size}<label class="check small"><input type="checkbox" bind:checked={others} /> Also show those of other devices, people and places</label>{/if}
  {#if place}
    <label class="check small"><input type="checkbox" bind:checked={always} /> <span>Mark them <strong>Always on</strong>: Home says when one is offline</span></label>
  {/if}
  <p class="small muted">Nothing changes for the devices. </p>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" disabled={busy || !picked.length} onclick={save}>{busy ? 'Adding…' : picked.length ? `Add ${picked.length}` : 'Add'}</button>
  {/snippet}
</Dialog>

<style>
  .check input { height: auto; }
</style>

<script>
  // Add connections to a person or place: from those that belong to nobody,
  // or, when asked, from others.
  import { assign } from './ownerActions.js';
  import { keyOf } from './owners.js';
  import ConnectionPicker from './ConnectionPicker.svelte';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), owner, page, onsaved = () => {} } = $props();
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
  const place = $derived(owner?.kind === 'place');
  const taken = $derived(new Map(page.owners.filter((o) => o.id !== owner?.id).flatMap((o) => o.clients.filter((c) => c.state !== 'missing' && c.state !== 'unknown').map((c) => [keyOf(c), { c, o }]))));
  const list = $derived(others ? [...page.free, ...[...taken.values()].map((x) => x.c)] : page.free);
  const picked = $derived(list.filter((c) => chosen.has(keyOf(c))));

  async function save() {
    busy = true;
    if (await assign(owner, picked, { alwaysOn: place && always })) {
      open = false;
      onsaved();
    }
    busy = false;
  }
</script>

<Dialog bind:open title="Add connections to {owner?.name}" wide>
  {#if list.length}
    <ConnectionPicker {list} servers={page.servers} bind:chosen ownerOf={(c) => (taken.has(keyOf(c)) ? `Now ${taken.get(keyOf(c)).o.name}'s: moves here` : '')} />
  {:else}
    <p class="muted">Every connection belongs to someone already.</p>
  {/if}
  {#if taken.size}<label class="check small"><input type="checkbox" bind:checked={others} /> Also show those of other people and places</label>{/if}
  {#if place}
    <label class="check small"><input type="checkbox" bind:checked={always} /> <span>Mark them <strong>Always on</strong>: Home says when one is offline</span></label>
  {/if}
  <p class="small muted">Nothing changes for the devices. To make a new connection, add a client on its server first.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" disabled={busy || !picked.length} onclick={save}>{busy ? 'Adding…' : picked.length ? `Add ${picked.length}` : 'Add'}</button>
  {/snippet}
</Dialog>

<style>
  .check input { height: auto; }
</style>

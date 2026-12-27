<script>
  // Whom one client (of the selected server) belongs to.
  import { api } from './api.js';
  import { servers } from './state.svelte.js';
  import { assign, unassign } from './ownerActions.js';
  import Dialog from './Dialog.svelte';
  import OwnerForm from './OwnerForm.svelte';

  let { open = $bindable(false), name, label = '', owner = null, onsaved = () => {} } = $props();
  let list = $state(null);
  let pick = $state('');
  let busy = $state(false);
  let form = $state();
  const me = $derived({ server: servers.current, name });
  let was = false;
  $effect(() => {
    if (open && !was) {
      pick = owner ? String(owner.id) : '';
      api('/owners').then((p) => (list = p.owners), () => (list = []));
    }
    was = open;
  });
  const of = (kind) => (list ?? []).filter((o) => o.kind === kind);

  async function save() {
    busy = true;
    const o = list.find((x) => String(x.id) === pick);
    if (o ? await assign(o, [me]) : !owner || (await unassign(owner, [me]))) {
      open = false;
      onsaved();
    }
    busy = false;
  }
</script>

<Dialog bind:open title="Who does {label || name} belong to?">
  <label class="field">
    <span>Person or place</span>
    <select bind:value={pick} disabled={!list}>
      <option value="">Nobody</option>
      {#each [['person', 'People'], ['place', 'Places']] as [kind, title] (kind)}
        {#if of(kind).length}<optgroup label={title}>{#each of(kind) as o (o.id)}<option value={String(o.id)}>{o.name}</option>{/each}</optgroup>{/if}
      {/each}
    </select>
    <span class="hint">Nothing changes for the device: it only groups the connections.</span>
  </label>
  <div><button class="btn small" onclick={() => { open = false; form.create('person', {}, [me]); }}>Add a new person or place</button></div>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" disabled={busy || !list || pick === (owner ? String(owner.id) : '')} onclick={save}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>
<OwnerForm bind:this={form} onsaved={() => onsaved()} />

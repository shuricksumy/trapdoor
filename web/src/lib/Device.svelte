<script>
  // One device: its connections on every node.
  import { api } from './api.js';
  import { bytes } from './format.js';
  import { navigate, readOnly, toast } from './state.svelte.js';
  import { ownerPage, ownerStatus, ownerTotals, sendable } from './owners.js';
  import AssignDialog from './AssignDialog.svelte';
  import DeviceForm from './DeviceForm.svelte';
  import DeviceNodes from './DeviceNodes.svelte';
  import Dialog from './Dialog.svelte';
  import LocationDialog from './LocationDialog.svelte';
  import OwnerIcon from './OwnerIcon.svelte';
  import PlacesPanel from './PlacesPanel.svelte';
  import SendOwner from './SendOwner.svelte';

  let { device, page, nameOf, reload } = $props();
  const owner = $derived(page.owners.find((o) => o.id === device.owner_id) ?? null);
  const st = $derived(ownerStatus({ kind: owner?.kind ?? 'person', clients: device.clients }, nameOf));
  const t = $derived(ownerTotals(device.clients));
  const canSend = $derived(owner && device.clients.some(sendable));

  let form = $state();
  let locate = $state();
  let adding = $state(false);
  let sending = $state(false);
  let removing = $state(false);
  let busy = $state(false);
  async function remove() {
    busy = true;
    try {
      await api(`/devices/${device.id}`, { method: 'DELETE' });
      toast(`Deleted ${device.name}. Its connections are still there.`);
      navigate(owner ? ownerPage(owner.id) : '/people?tab=devices');
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = false;
    }
  }
</script>

<a class="back small" href={owner ? ownerPage(owner.id) : '/people?tab=devices'}>← {owner ? owner.name : 'Devices'}</a>
<header class="head">
  <div class="who">
    <span class={{ icon: true, on: t.online }}><OwnerIcon kind="device" size={28} /></span>
    <div class="title">
      <h1>{device.name}</h1>
      <p class="sub"><span class="pill {st.tone}">{st.label}</span><span class="muted small">{st.detail}</span></p>
      <p class="sub small">{#if owner}<a class="owner" href={ownerPage(owner.id)}><OwnerIcon kind={owner.kind} size={15} />{owner.name}</a>{:else}<span class="faint">Belongs to nobody</span>{/if}<span class="faint">{bytes(t.upload + t.download)} this month</span></p>
    </div>
  </div>
  <div class="buttons admin-only">
    {#if canSend}<button class="btn primary" onclick={() => (sending = true)}>Email the profiles</button>{/if}
    <button class="btn" onclick={() => (adding = true)}>Use existing connections</button>
    <button class="btn" onclick={() => locate.edit('device', device.id, device.name)}>Location</button>
    <button class="btn" onclick={() => form.edit(device)}>Edit</button>
    <button class="btn danger" onclick={() => (removing = true)}>Delete</button>
  </div>
</header>

{#if device.comment || !readOnly()}
  <section class="panel note">
    {#if device.comment}<p class="text">{device.comment}</p>{:else}<p class="faint small">No comment: where the device is, or how to reach it.</p>{/if}
    <button class="btn small admin-only" onclick={() => form.edit(device)}>{device.comment ? 'Edit' : 'Add'}</button>
  </section>
{/if}

<section class="panel"><div class="panel-head"><h2>Connections by node</h2></div><div class="nodes"><DeviceNodes {device} {owner} {page} {reload} /></div></section>

{#if device.clients.length}<PlacesPanel query="device={device.id}" clients={device.clients} />{/if}

<DeviceForm bind:this={form} owners={page.owners} onsaved={reload} />
<AssignDialog bind:open={adding} target={{ type: 'device', id: device.id, name: device.name, kind: owner?.kind }} {page} onsaved={reload} />
{#if owner}<SendOwner bind:open={sending} owner={{ ...owner, clients: device.clients }} title="Email the profiles of {device.name}" servers={page.servers} onsent={reload} />{/if}
<Dialog bind:open={removing} title="Delete {device.name}?">
  <p>Only the device and its comment are deleted. {device.clients.length ? (owner ? `Its connections keep working and stay with ${owner.name}, without a device.` : 'Its connections keep working and belong to nobody.') : ''}</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (removing = false)}>Cancel</button>
    <button class="btn danger solid" disabled={busy} onclick={remove}>Delete</button>
  {/snippet}
</Dialog>
<LocationDialog bind:this={locate} />

<style>
  .back { display: inline-block; margin-bottom: var(--space-3); text-decoration: none; }
  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--space-4); margin-bottom: var(--space-5); }
  .who { display: flex; align-items: center; gap: var(--space-4); min-width: 0; }
  .icon { flex: none; display: grid; place-items: center; width: 56px; height: 56px; border-radius: 50%; background: var(--sunken); color: var(--ink-2); }
  .icon.on { background: var(--accent-soft); color: var(--accent); }
  .title { min-width: 0; }
  .title h1 { overflow-wrap: anywhere; }
  .sub { display: flex; flex-wrap: wrap; align-items: center; gap: 4px var(--space-3); margin-top: 6px; }
  .owner { display: inline-flex; align-items: center; gap: 5px; font-weight: 500; text-decoration: none; }
  .buttons { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  .note { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-3); margin-bottom: var(--space-4); padding: var(--space-3) var(--space-5); }
  .text { white-space: pre-wrap; overflow-wrap: anywhere; min-width: 0; }
  .nodes { margin-top: var(--space-3); border-top: 1px solid var(--line); overflow: hidden; border-radius: 0 0 var(--radius-m) var(--radius-m); }
</style>

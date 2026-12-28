<script>
  // One device: its connections on every node.
  import { api } from './api.js';
  import { bytes } from './format.js';
  import { triedText } from './emergency.js';
  import { navigate, readOnly, toast } from './state.svelte.js';
  import { blockState, deviceStatus, keyOf, labelOf, lastOnline, ownerPage, ownerTotals, sendable, shares } from './owners.js';
  import AssignDialog from './AssignDialog.svelte';
  import BlockDevice from './BlockDevice.svelte';
  import DeviceForm from './DeviceForm.svelte';
  import DeviceConnections from './DeviceConnections.svelte';
  import Dialog from './Dialog.svelte';
  import Facts from './Facts.svelte';
  import LocationDialog from './LocationDialog.svelte';
  import NodesPanel from './NodesPanel.svelte';
  import OwnerIcon from './OwnerIcon.svelte';
  import PlacesPanel from './PlacesPanel.svelte';
  import SendOwner from './SendOwner.svelte';
  import TrafficShare from './TrafficShare.svelte';

  let { device, page, nameOf, reload } = $props();
  const owner = $derived(page.owners.find((o) => o.id === device.owner_id) ?? null);
  const st = $derived(deviceStatus({ kind: owner?.kind ?? 'person', clients: device.clients }, nameOf));
  const t = $derived(ownerTotals(device.clients));
  const tried = $derived(device.clients.filter((c) => c.tried));
  const canSend = $derived(owner && device.clients.some(sendable));

  const use = $derived(shares(device.clients.map((c) => ({ key: keyOf(c), label: `${labelOf(c)}, ${nameOf(c.server)}`, clients: [c] }))));
  const facts = $derived([
    { k: 'Online now', v: `${t.online} of ${t.usable}` },
    { k: 'Downloaded this month', v: bytes(t.download) },
    { k: 'Uploaded this month', v: bytes(t.upload) },
    { k: 'Last online', v: lastOnline(device.clients) },
  ]);

  let form = $state();
  let locate = $state();
  let adding = $state(false);
  let sending = $state(false);
  let blocking = $state(false);
  let removing = $state(false);
  const canBlock = $derived(blockState(device.clients).open.length > 0);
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
    </div>
  </div>
  <div class="buttons admin-only">
    {#if canSend}<button class="btn primary" onclick={() => (sending = true)}>Email the profiles</button>{/if}
    <button class="btn" onclick={() => (adding = true)}>Use existing connections</button>
    <button class="btn" onclick={() => locate.edit('device', device.id, device.name)}>Location</button>
    <button class="btn" onclick={() => form.edit(device)}>Edit</button>
    {#if canBlock}<button class="btn danger" onclick={() => (blocking = true)}>Block</button>{/if}
    <button class="btn danger" onclick={() => (removing = true)}>Delete</button>
  </div>
</header>

{#if tried.length}
  <div class="banner bad" role="alert"><strong>Somebody has this device switched on.</strong> It tried to connect and was refused:
    {#each tried as c, i (keyOf(c))}{i ? '; ' : ' '}{labelOf(c)}, {triedText(c.tried)}{/each}.</div>
{/if}
<Facts items={facts} />

<div class="columns">
  <div class="col">
    {#if device.clients.length}<PlacesPanel query="device={device.id}" clients={device.clients} few={3} tall />{/if}
    <section class="panel conns"><div class="panel-head"><h2>Connections</h2></div><DeviceConnections {device} {owner} {page} {reload} /></section>
  </div>
  <div class="col">
    <section class="panel">
      <div class="panel-head"><h2>About</h2><button class="btn small admin-only" onclick={() => form.edit(device)}>Edit</button></div>
      <div class="panel-body about">
        <p class="row"><span class="muted small">Belongs to</span>{#if owner}<a class="owner" href={ownerPage(owner.id)}><OwnerIcon kind={owner.kind} size={15} />{owner.name}</a>{:else}<span>nobody</span>{/if}</p>
        {#if device.comment}<p class="text">{device.comment}</p>
        {:else if !readOnly()}<p class="faint small">No comment: where the device is, or how to reach it.</p>{/if}
      </div>
    </section>
    {#if use.length > 1}<TrafficShare rows={use} />{/if}
    <NodesPanel clients={device.clients} {page} {reload} />
  </div>
</div>

<DeviceForm bind:this={form} owners={page.owners} onsaved={reload} />
<AssignDialog bind:open={adding} target={{ type: 'device', id: device.id, name: device.name, kind: owner?.kind }} {page} onsaved={reload} />
{#if owner}<SendOwner bind:open={sending} owner={{ ...owner, clients: device.clients }} title="Email the profiles of {device.name}" servers={page.servers} onsent={reload} />{/if}
<BlockDevice bind:open={blocking} {device} {nameOf} {reload} />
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
  .banner { margin-bottom: var(--space-4); }
  .conns { overflow: hidden; }
  .conns .panel-head { padding-bottom: var(--space-4); }
  .about { display: grid; gap: var(--space-3); padding-top: var(--space-3); }
  .row { display: flex; justify-content: space-between; align-items: baseline; gap: var(--space-4); }
  .text { white-space: pre-wrap; overflow-wrap: anywhere; min-width: 0; }
</style>

<script>
  // One person or place: its connections on every server.
  import { api } from './api.js';
  import { bytes } from './format.js';
  import { navigate, readOnly, toast } from './state.svelte.js';
  import { unassign } from './ownerActions.js';
  import { devicePage, keyOf, ownerStatus, ownerTotals, sendable, serverText } from './owners.js';
  import { typeNames } from './location.js';
  import AssignDialog from './AssignDialog.svelte';
  import ConnectionLine from './ConnectionLine.svelte';
  import DeviceForm from './DeviceForm.svelte';
  import DeviceNodes from './DeviceNodes.svelte';
  import Dialog from './Dialog.svelte';
  import LocationDialog from './LocationDialog.svelte';
  import GiveDialog from './GiveDialog.svelte';
  import OwnerForm from './OwnerForm.svelte';
  import OwnerIcon from './OwnerIcon.svelte';
  import PlacesPanel from './PlacesPanel.svelte';
  import SendOwner from './SendOwner.svelte';

  let { owner, page, nameOf, reload } = $props();
  const place = $derived(owner.kind === 'place');
  const st = $derived(ownerStatus(owner, nameOf));
  const t = $derived(ownerTotals(owner.clients));
  const by = $derived(new Map(page.servers.map((s) => [s.id, s])));
  const canSend = $derived(owner.clients.some(sendable));

  const devices = $derived(page.devices.filter((d) => d.owner_id === owner.id));
  const loose = $derived(owner.clients.filter((c) => !c.device));

  let form = $state();
  let locate = $state();
  let deviceForm = $state();
  let giving = $state();
  let adding = $state(false);
  let sending = $state(false);
  let removing = $state(false);
  let busy = $state(false);

  async function takeAway(c) {
    busy = true;
    if (await unassign({ type: 'owner', id: owner.id }, [c])) await reload();
    busy = false;
  }
  async function remove() {
    busy = true;
    try {
      await api(`/owners/${owner.id}`, { method: 'DELETE' });
      toast(`Deleted ${owner.name}. The connections are still there.`);
      navigate('/people');
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = false;
    }
  }
</script>

<a class="back small" href="/people">← People & places</a>
<header class="head">
  <div class="who">
    <span class={{ icon: true, on: t.online }}><OwnerIcon kind={owner.kind} size={28} /></span>
    <div class="title">
      <h1>{owner.name}</h1>
      <p class="sub"><span class="pill {st.tone}">{st.label}</span><span class="muted small">{st.detail}</span>{#if owner.email}<span class="faint small">{owner.email}</span>{/if}</p>
    </div>
  </div>
  <div class="buttons admin-only">
    <button class={{ btn: true, primary: place || !canSend }} onclick={() => deviceForm.create(owner.id)}>Add a device</button>
    {#if canSend}<button class={{ btn: true, primary: !place }} onclick={() => (sending = true)}>Email the profiles</button>{/if}
    <button class="btn" onclick={() => locate.edit('owner', owner.id, owner.name)}>Location</button>
    <button class="btn" onclick={() => form.edit(owner)}>Edit</button>
    <button class="btn danger" onclick={() => (removing = true)}>Delete</button>
  </div>
</header>

<section class="facts" aria-label="At a glance">
  <div><span class="k">Online now</span><span class="v">{t.online} of {t.usable}</span></div>
  <div><span class="k">Downloaded this month</span><span class="v">{bytes(t.download)}</span></div>
  <div><span class="k">Uploaded this month</span><span class="v">{bytes(t.upload)}</span></div>
  <div><span class="k">Total this month</span><span class="v">{bytes(t.download + t.upload)}</span></div>
</section>

{#if owner.note || !readOnly()}
  <section class="panel note">
    <div class="panel-head"><h2>Note</h2><button class="btn small" onclick={() => form.edit(owner)}>{owner.note ? 'Edit' : 'Add'}</button></div>
    {#if owner.note}<p class="panel-body text">{owner.note}</p>
    {:else}<p class="panel-body faint small">{place ? 'Its local network, who can restart the router, what else runs there (e.g. Tailscale).' : 'What to know about this person, e.g. which devices they use.'}</p>{/if}
  </section>
{/if}

{#each devices as d (d.id)}
  {@const ds = ownerStatus({ kind: owner.kind, clients: d.clients }, nameOf)}
  <details class="panel device" open={devices.length <= 3}>
    <summary>
      <OwnerIcon kind="device" />
      <span class="dname"><a class="client-link" href={devicePage(d.id)}><strong>{d.name}</strong></a>{#if d.comment}<span class="small muted comment">{d.comment}</span>{/if}</span>
      <span class="pill {ds.tone}">{ds.label}</span>
    </summary>
    <DeviceNodes device={d} {owner} {page} {reload} />
  </details>
{:else}
  <section class="panel device"><p class="empty">No devices yet. Add {place ? 'the ones at this place, like a router' : 'a phone or laptop'}, then its connections: each node shows with a button to add one.</p></section>
{/each}

{#if loose.length || !readOnly()}
<section class="panel">
  <div class="panel-head"><h2>Without a device</h2><button class="btn small" onclick={() => (adding = true)}>Add existing connections</button></div>
  {#if loose.length}
    <ul class="conns">
      {#each loose as c (keyOf(c))}
        {@const s = by.get(c.server)}
        <li><ConnectionLine {c} kind={owner.kind} sub={serverText(s?.name ?? c.server, typeNames[s?.type])}>
          <button class="btn small" onclick={() => giving.give([c], page, { type: 'owner', id: owner.id })}>Move to a device</button>
          <button class="btn small ghost" disabled={busy} onclick={() => takeAway(c)} title="It keeps working, but no longer belongs to {owner.name}">Unassign</button>
        </ConnectionLine></li>
      {/each}
    </ul>
  {:else}<p class="panel-body faint small">None. Connections can belong to {owner.name} directly when the device does not matter.</p>{/if}
</section>
{/if}

{#if owner.clients.length}<PlacesPanel query="owner={owner.id}" clients={owner.clients} />{/if}

<DeviceForm bind:this={deviceForm} owners={page.owners} onsaved={reload} />
<GiveDialog bind:this={giving} onsaved={reload} />
<OwnerForm bind:this={form} onsaved={reload} />
<AssignDialog bind:open={adding} target={{ type: 'owner', id: owner.id, name: owner.name, kind: owner.kind }} {page} onsaved={reload} />
<SendOwner bind:open={sending} {owner} servers={page.servers} onsent={reload} />
<Dialog bind:open={removing} title="Delete {owner.name}?">
  <p>Only {owner.name} and the note are deleted. {owner.clients.length ? 'The connections keep working and belong to nobody; the devices stay too.' : ''}</p>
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
  .sub { display: flex; flex-wrap: wrap; align-items: center; gap: 4px var(--space-2); margin-top: 6px; }
  .buttons { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  .facts { display: grid; grid-template-columns: repeat(4, 1fr); margin-bottom: var(--space-5); border-block: 1px solid var(--line); }
  .facts > div { display: grid; gap: 2px; padding: var(--space-4) var(--space-3) var(--space-4) 0; }
  .facts > div + div { padding-left: var(--space-4); border-left: 1px solid var(--line); }
  .k { font-size: var(--step--1); color: var(--ink-2); }
  .v { font-size: 1.3rem; font-weight: 500; }
  .note { margin-bottom: var(--space-4); }
  .panel-head { align-items: center; }
  .text { white-space: pre-wrap; overflow-wrap: anywhere; }
  .conns { list-style: none; margin: var(--space-3) 0 0; padding: 0; }
  .conns li { padding: var(--space-3) var(--space-5); border-top: 1px solid var(--line); }
  .device { margin-bottom: var(--space-4); overflow: hidden; }
  summary { display: flex; align-items: center; gap: var(--space-3); padding: var(--space-4) var(--space-5); cursor: pointer; list-style: none; }
  summary::-webkit-details-marker { display: none; }
  summary::after { content: '▸'; color: var(--ink-3); }
  details[open] > summary::after { content: '▾'; }
  details[open] > summary { border-bottom: 1px solid var(--line); }
  summary > :global(svg) { flex: none; color: var(--ink-2); }
  .dname { flex: 1; display: grid; min-width: 0; overflow-wrap: anywhere; }
  .dname strong { font-size: var(--step-1); font-weight: 600; }
  .comment { white-space: pre-wrap; }
  @media (max-width: 760px) {
    .facts { grid-template-columns: 1fr 1fr; }
    .facts > div:nth-child(odd) { padding-left: 0; border-left: 0; }
    .facts > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
    .conns li, summary { padding-inline: var(--space-4); }
  }
</style>

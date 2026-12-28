<script>
  // One person or place: its connections on every server.
  import { api } from './api.js';
  import { bytes } from './format.js';
  import { navigate, readOnly, toast } from './state.svelte.js';
  import { unassign } from './ownerActions.js';
  import { devicePage, keyOf, deviceStatus, lastOnline, ownerStatus, ownerTotals, sendable, serverText, shares } from './owners.js';
  import { typeNames } from './location.js';
  import AssignDialog from './AssignDialog.svelte';
  import ConnectionLine from './ConnectionLine.svelte';
  import DeviceForm from './DeviceForm.svelte';
  import DeviceConnections from './DeviceConnections.svelte';
  import Dialog from './Dialog.svelte';
  import LocationDialog from './LocationDialog.svelte';
  import Facts from './Facts.svelte';
  import GiveDialog from './GiveDialog.svelte';
  import NodesPanel from './NodesPanel.svelte';
  import OwnerForm from './OwnerForm.svelte';
  import OwnerIcon from './OwnerIcon.svelte';
  import PlacesPanel from './PlacesPanel.svelte';
  import SendOwner from './SendOwner.svelte';
  import TrafficShare from './TrafficShare.svelte';

  let { owner, page, nameOf, reload } = $props();
  const place = $derived(owner.kind === 'place');
  const st = $derived(ownerStatus(owner, nameOf));
  const t = $derived(ownerTotals(owner.clients));
  const by = $derived(new Map(page.servers.map((s) => [s.id, s])));
  const canSend = $derived(owner.clients.some(sendable));

  const devices = $derived(page.devices.filter((d) => d.owner_id === owner.id));
  const loose = $derived(owner.clients.filter((c) => !c.device));

  const use = $derived(shares([...devices.map((d) => ({ key: d.id, label: d.name, href: devicePage(d.id), clients: d.clients })), { key: 0, label: 'Without a device', clients: loose }]));
  const facts = $derived([
    { k: 'Online now', v: `${t.online} of ${t.usable}` },
    { k: 'Devices', v: devices.length, sub: `${t.all} ${t.all === 1 ? 'connection' : 'connections'}` },
    { k: 'Traffic this month', v: bytes(t.download + t.upload), sub: `↓ ${bytes(t.download)} · ↑ ${bytes(t.upload)}` },
    { k: 'Last online', v: lastOnline(owner.clients) },
  ]);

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
      <p class="sub"><span class="pill {st.tone}">{st.label}</span><span class="muted small">{st.detail}</span></p>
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

<Facts items={facts} />

<div class="columns">
  <div class="col">
    {#if owner.clients.length}<PlacesPanel query="owner={owner.id}" clients={owner.clients} few={3} tall />{/if}

    {#each devices as d (d.id)}
      {@const ds = deviceStatus({ kind: owner.kind, clients: d.clients }, nameOf)}
      <section class="panel device" aria-label={d.name}>
        <div class="dhead">
          <OwnerIcon kind="device" />
          <span class="dname"><a class="client-link" href={devicePage(d.id)}><strong>{d.name}</strong></a>{#if d.comment}<span class="small muted comment">{d.comment}</span>{/if}</span>
          <span class="pill {ds.tone}">{ds.label}</span>
        </div>
        <DeviceConnections device={d} {owner} {page} {reload} />
      </section>
    {:else}
      <section class="panel"><p class="empty">No devices yet. Add {place ? 'the ones at this place, like a router' : 'a phone or laptop'}, then its connections: each server shows as a button to add one.</p></section>
    {/each}

    {#if loose.length}
      <section class="panel device">
        <div class="dhead"><span class="dname"><strong>Without a device</strong></span></div>
        <ul class="conns">
          {#each loose as c (keyOf(c))}
            {@const s = by.get(c.server)}
            <li><ConnectionLine {c} kind={owner.kind} sub={serverText(s?.name ?? c.server, typeNames[s?.type])}>
              <button class="btn small" onclick={() => giving.give([c], page, { type: 'owner', id: owner.id })}>Move to a device</button>
              <button class="btn small ghost" disabled={busy} onclick={() => takeAway(c)} title="It keeps working, but no longer belongs to {owner.name}">Unassign</button>
            </ConnectionLine></li>
          {/each}
        </ul>
      </section>
    {/if}
  </div>

  <div class="col">
    <section class="panel">
      <div class="panel-head"><h2>About</h2><button class="btn small admin-only" onclick={() => form.edit(owner)}>Edit</button></div>
      <div class="panel-body about">
        <p class="row"><span class="muted small">{place ? 'Contact' : 'Email'}</span><span>{owner.email || 'not set'}</span></p>
        {#if owner.note}<p class="text">{owner.note}</p>
        {:else if !readOnly()}<p class="faint small">{place ? 'No note: its local network, who can restart the router, what else runs there.' : 'No note: what to know about this person.'}</p>{/if}
      </div>
    </section>
    {#if use.length > 1}<TrafficShare rows={use} />{/if}
    <NodesPanel clients={owner.clients} {page} {reload} />
    {#if !readOnly()}
      <section class="panel">
        <div class="panel-head"><h2>Existing connections</h2><button class="btn small" onclick={() => (adding = true)}>Add</button></div>
        <p class="panel-body faint small">Clients that are already on a server. They can belong to {owner.name} directly, or be moved to a device later.</p>
      </section>
    {/if}
  </div>
</div>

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
  .panel-head { align-items: center; }
  .text { white-space: pre-wrap; overflow-wrap: anywhere; }
  .conns { list-style: none; margin: 0; padding: 0; }
  .conns li { padding: var(--space-3) var(--space-5); border-top: 1px solid var(--line); }
  .device { overflow: hidden; }
  .dhead { display: flex; align-items: center; gap: var(--space-3); padding: var(--space-4) var(--space-5); }
  .dhead > :global(svg) { flex: none; color: var(--ink-2); }
  .about { display: grid; gap: var(--space-3); padding-top: var(--space-3); }
  .row { display: flex; justify-content: space-between; align-items: baseline; gap: var(--space-4); }
  .row span:last-child { min-width: 0; text-align: right; overflow-wrap: anywhere; }
  .dname { flex: 1; display: grid; min-width: 0; overflow-wrap: anywhere; }
  .dname strong { font-size: var(--step-1); font-weight: 600; }
  .comment { white-space: pre-wrap; }
  @media (max-width: 760px) {
    .conns li, .dhead { padding-inline: var(--space-4); }
  }
</style>

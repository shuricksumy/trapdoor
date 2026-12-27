<script>
  // One person or place: its connections on every server.
  import { api } from './api.js';
  import { bytes, dateTime, relative } from './format.js';
  import { navigate, readOnly, selectServer, toast } from './state.svelte.js';
  import { clientPage } from './client.js';
  import { unassign } from './ownerActions.js';
  import { connectionPill, keyOf, labelOf, ownerStatus, ownerTotals, sendable, serverText } from './owners.js';
  import { typeNames } from './location.js';
  import AssignDialog from './AssignDialog.svelte';
  import Dialog from './Dialog.svelte';
  import OwnerForm from './OwnerForm.svelte';
  import OwnerIcon from './OwnerIcon.svelte';
  import SendOwner from './SendOwner.svelte';

  let { owner, page, nameOf, reload } = $props();
  const place = $derived(owner.kind === 'place');
  const st = $derived(ownerStatus(owner, nameOf));
  const t = $derived(ownerTotals(owner.clients));
  const by = $derived(new Map(page.servers.map((s) => [s.id, s])));
  const canSend = $derived(owner.clients.some(sendable));

  let form = $state();
  let adding = $state(false);
  let sending = $state(false);
  let removing = $state(false);
  let busy = $state(false);

  async function takeAway(c) {
    busy = true;
    if (await unassign(owner, [c])) await reload();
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
    <button class={{ btn: true, primary: place || !canSend }} onclick={() => (adding = true)}>Add connections</button>
    {#if canSend}<button class={{ btn: true, primary: !place }} onclick={() => (sending = true)}>Email the profiles</button>{/if}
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

<section class="panel">
  <div class="panel-head"><h2>Connections</h2></div>
  {#if owner.clients.length}
    <ul class="conns">
      {#each owner.clients as c (keyOf(c))}
        {@const s = by.get(c.server)}
        {@const p = connectionPill(c, owner.kind)}
        <li>
          <div class="what">
            <span>{#if c.state === 'missing' || !s}<strong>{labelOf(c)}</strong>{:else}<a class="client-link" href={clientPage(c.name)} onclick={() => selectServer(c.server)}><strong>{labelOf(c)}</strong></a>{/if}{#if c.always_on}<span class="tag">Always on</span>{/if}</span>
            <span class="small muted">{serverText(s?.name ?? c.server, typeNames[s?.type])}</span>
            {#if s?.purpose}<span class="small purpose">{s.purpose}</span>{/if}
          </div>
          <div class="state">
            <span class="pill {p.tone}" title={p.title}>{p.label}</span>
            <span class="faint small">{#if c.online}since {dateTime(c.since)}{:else if c.last_seen}{relative(c.last_seen)}{:else}never online{/if}</span>
          </div>
          <div class="use small">{bytes(c.upload + c.download)}<span class="faint">{' '}this month</span></div>
          <button class="btn small admin-only" disabled={busy} onclick={() => takeAway(c)} title="It keeps working, but no longer belongs to {owner.name}">Unassign</button>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="empty">No connections yet. Add the ones {place ? 'at this place' : 'this person uses'}: OpenVPN, WireGuard and AmneziaWG clients of any server.</p>
  {/if}
</section>

<OwnerForm bind:this={form} onsaved={reload} />
<AssignDialog bind:open={adding} {owner} {page} onsaved={reload} />
<SendOwner bind:open={sending} {owner} servers={page.servers} onsent={reload} />
<Dialog bind:open={removing} title="Delete {owner.name}?">
  <p>Only {owner.name} and the note are deleted. {owner.clients.length ? 'The connections stay, keep working, and belong to nobody.' : ''}</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (removing = false)}>Cancel</button>
    <button class="btn danger solid" disabled={busy} onclick={remove}>Delete</button>
  {/snippet}
</Dialog>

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
  .conns li { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 1.4fr) minmax(110px, 0.8fr) auto; align-items: center; gap: var(--space-3); padding: var(--space-3) var(--space-5); border-top: 1px solid var(--line); }
  .what { display: grid; min-width: 0; overflow-wrap: anywhere; }
  .what strong { font-weight: 500; }
  .purpose { color: var(--accent); }
  .tag { margin-left: 6px; padding: 0 6px; border: 1px solid var(--line); border-radius: 5px; color: var(--ink-2); font-size: 11px; white-space: nowrap; }
  .state { display: flex; flex-wrap: wrap; align-items: center; gap: 2px var(--space-2); }
  @media (max-width: 760px) {
    .facts { grid-template-columns: 1fr 1fr; }
    .facts > div:nth-child(odd) { padding-left: 0; border-left: 0; }
    .facts > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
    .conns li { grid-template-columns: minmax(0, 1fr) auto; }
    .state { grid-column: 1 / -1; grid-row: 2; }
    .use { grid-column: 1 / -1; grid-row: 3; }
  }
</style>

<script>
  import { onMount } from 'svelte';
  import { api, apiURL, poll } from '../lib/api.js';
  import { date } from '../lib/format.js';
  import { toast, settings, emergencyFor } from '../lib/state.svelte.js';
  import EmergencyDialog from '../lib/EmergencyDialog.svelte';
  import RefusedDevices from '../lib/RefusedDevices.svelte';
  import Dialog from '../lib/Dialog.svelte';
  import TwoFactor from '../lib/TwoFactor.svelte';
  import NetworkDialog from '../lib/NetworkDialog.svelte';
  import NamedNetworks from '../lib/NamedNetworks.svelte';
  import { placeMenu } from '../lib/menu.js';
  import SendProfile from '../lib/SendProfile.svelte';
  import Lifetime from '../lib/Lifetime.svelte';
  import ClientTable from '../lib/ClientTable.svelte';
  import CheckClient from '../lib/CheckClient.svelte';
  import CertConfirm from '../lib/CertConfirm.svelte';
  import DisplayName from '../lib/DisplayName.svelte';
  import { clientRows } from '../lib/client.js';
  import { certAction, loadUsage, setNotify as saveNotify } from '../lib/clientActions.js';

  let twoFactor = $state({ open: false, name: '' });
  let network = $state({ open: false, name: '' });
  let namedOpen = $state(false);
  let staticIPs = $state({});
  let emails = $state({}); // client → email address
  let mailing = $state({ open: false, name: '' });

  let certs = $state([]);
  let notify = $state({}); // name → true: online / offline messages on
  let live = $state([]);
  let usage = $state({}); // when last seen, this month's traffic
  let loadError = $state('');
  let loaded = $state(false);

  async function setNotify(name, on) {
    if (await saveNotify(name, on)) notify = { ...notify, [name]: on || undefined };
  }

  async function load() {
    try {
      certs = await api('/certs');
      loadError = '';
    } catch (e) {
      loadError = e.message;
    } finally {
      loaded = true;
    }
    api('/attempts?days=1').then((a) => (refused = a.refused ?? [])).catch(() => {});
    api('/emails').then((m) => (emails = m)).catch(() => {});
    api('/notify').then((m) => (notify = m)).catch(() => {});
    try {
      staticIPs = (await api('/network')).static_ips ?? {};
    } catch {
      staticIPs = {};
    }
    api('/sessions').then((l) => (live = l.sessions), () => (live = []));
  }
  onMount(() => poll(load, 20000));
  onMount(() => poll(async () => (usage = { ...usage, ...(await loadUsage()) }), 120000));

  // Server certificates are not clients; they are managed with the server setup.
  const clientCerts = $derived(certs.filter((c) => c.kind !== 'server'));
  const replaced = $derived(clientCerts.filter((c) => !c.current).sort((a, b) => a.name.localeCompare(b.name)));
  const rows = $derived(clientRows(certs, { ...usage, live, staticIPs, emails, notify, refused, emergency: emergencyFor, warnDays: settings.expiryWarnDays }));
  const expired = $derived(rows.filter((r) => r.state === 'expired').length);
  const expiring = $derived(rows.filter((r) => r.state === 'expiring').length);

  // Clients a named network can be given to: every current, not revoked one (whatever the filter).
  const namedClients = $derived(clientCerts.filter((c) => c.current && c.status !== 'revoked').map((c) => c.name).sort());

  // Several at once (renew): the checkboxes only show in this mode.
  let selecting = $state(false);
  let selected = $state(new Set());
  function selectAttention() {
    selecting = true;
    selected = new Set(rows.filter((r) => r.state === 'expiring' || r.state === 'expired').map((r) => r.name));
  }
  function stopSelecting() {
    selecting = false;
    selected = new Set();
  }

  // The server's lifetime for new and renewed certificates (0 = 825 days).
  let defaultDays = $state(825);
  async function loadDefaults() {
    try {
      defaultDays = (await api('/cert-defaults')).validity_days || 825;
    } catch {
      defaultDays = 825;
    }
  }
  onMount(loadDefaults);

  let bulk = $state({ open: false, validity: 825, busy: false, results: null });
  async function renewSelected() {
    bulk.busy = true;
    try {
      const res = await api('/certs/renew', { method: 'POST', body: { names: [...selected], validity_days: Number(bulk.validity) } });
      bulk.results = res;
      const ok = res.filter((r) => r.ok).length;
      toast(`Renewed ${ok} of ${res.length}. Each device needs its new profile.`, ok === res.length ? 'ok' : 'bad');
      selected = new Set(res.filter((r) => !r.ok).map((r) => r.name));
      await load();
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      bulk.busy = false;
    }
  }

  // Create
  let createOpen = $state(false);
  let form = $state({ name: '', notes: '', passphrase: '', validity: 825, makeDefault: false });
  let presetLife = $state(true);
  let showPass = $state(false);
  let busy = $state(false);
  let formError = $state('');
  const nameOk = $derived(/^[A-Za-z0-9][A-Za-z0-9_.@-]{0,63}$/.test(form.name) && form.name !== 'ca');

  function openCreate() {
    form = { name: '', notes: '', passphrase: '', validity: defaultDays, makeDefault: false };
    formError = '';
    showPass = false;
    createOpen = true;
  }

  async function create(e) {
    e.preventDefault();
    busy = true;
    formError = '';
    try {
      const body = { name: form.name, validity_days: Number(form.validity) };
      if (form.passphrase) body.passphrase = form.passphrase;
      if (form.notes.trim()) body.notes = form.notes.trim();
      await api('/certs', { method: 'POST', body });
      if (form.makeDefault && presetLife && Number(form.validity) !== defaultDays) {
        await api('/cert-defaults', { method: 'PUT', body: { validity_days: Number(form.validity) } });
        await loadDefaults();
      }
      createOpen = false;
      toast(`Created ${form.name}. Download the profile to set up the device.`);
      await load();
    } catch (err) {
      formError = err.message;
    } finally {
      busy = false;
    }
  }

  // Row actions
  let naming = $state({ open: false, name: '', notes: '' });
  const openNaming = (name) => (naming = { open: true, name, notes: certs.find((c) => c.name === name && c.current)?.notes ?? '' });
  let confirm = $state({ open: false, kind: '', name: '' });
  const ask = (kind, name) => (confirm = { open: true, kind, name });
  const act = async (kind, name) => (await certAction(kind, name)) && load();

  let checking = $state({ open: false, name: '' });
  const isOnline = (name) => live.some((s) => s.name === name);
  // A menu item: closes the menu, then does its thing.
  const pick = (fn) => (e) => {
    e.currentTarget.closest('details').open = false;
    fn();
  };

  // Devices that are back but refused, and emergency access for one of them.
  let refused = $state([]);
  let emergency = $state({ open: false, client: null });
  function openEmergency(c) {
    const r = refused.find((x) => x.name === c.name);
    const cert = certs.find((x) => x.name === c.name && x.current);
    emergency = { open: true, client: { name: c.name, label: cert?.notes || '', revoked: cert?.status === 'revoked', ip: r?.ip ?? '' } };
  }
</script>

<header class="head">
  <div>
    <h1>Clients</h1>
    <p class="muted">One entry per device. Open one for its traffic, connections and settings.</p>
  </div>
  <div class="head-actions">
    <button class="btn" onclick={() => (namedOpen = true)}>Named networks</button>
    {#if rows.length > 1 && !selecting}<button class="btn" onclick={() => (selecting = true)}>Select</button>{/if}
    <button class="btn primary" onclick={openCreate}>New client</button>
  </div>
</header>

{#if loadError}<div class="banner bad" role="alert">Could not load clients: {loadError}</div>{/if}

<RefusedDevices list={refused} onemergency={openEmergency} />

{#if selecting}
  <div class="bulkbar" role="region" aria-label="Selected clients">
    <span><strong>{selected.size}</strong> selected</span>
    <button class="btn small primary" disabled={!selected.size} onclick={() => { bulk.results = null; bulk.validity = defaultDays; bulk.open = true; }}>Renew selected</button>
    <button class="btn small ghost" onclick={stopSelecting}>Done</button>
  </div>
{:else if expiring + expired > 0}
  <div class="banner warn attention">
    <span>
      {expiring + expired} client {expiring + expired === 1 ? 'certificate needs' : 'certificates need'} renewing
      ({[expired && `${expired} expired`, expiring && `${expiring} within ${settings.expiryWarnDays} days`].filter(Boolean).join(', ')}).
    </span>
    <button class="btn small" onclick={selectAttention}>Select them</button>
  </div>
{/if}

<ClientTable {rows} {loaded} {selecting} bind:selected empty="No clients yet. Create the first one to get a profile for a phone or laptop.">
  {#snippet actions(r)}
    {@const usable = r.state === 'ok' || r.state === 'expiring'}
    {#if usable}<a class="btn small" href={apiURL(`/certs/${encodeURIComponent(r.name)}/ovpn`)} download="{r.name}.ovpn" title="Download the profile of {r.label}">Profile</a>{/if}
    <details class="menu" ontoggle={placeMenu}>
      <summary class="btn small ghost" aria-label="More actions for {r.label}">More</summary>
      <div class="menu-list">
        <button onclick={pick(() => (checking = { open: true, name: r.name, label: r.label }))}>Check this client</button>
        {#if usable}<button onclick={pick(() => (mailing = { open: true, name: r.name }))}>Email the profile</button>{/if}
        {#if r.online}<button onclick={pick(() => act('disconnect', r.name))}>Disconnect</button>{/if}
        {#if r.state !== 'off'}
          <button onclick={pick(() => openNaming(r.name))}>Display name</button>
          <button onclick={pick(() => (network = { open: true, name: r.name }))}>Network</button>
          <button onclick={pick(() => (twoFactor = { open: true, name: r.name }))}>Two-factor login</button>
          <button onclick={pick(() => setNotify(r.name, !r.notify))}>Online / offline messages: {r.notify ? 'off' : 'on'}</button>
          <button onclick={pick(() => ask('renew', r.name))}>Renew</button>
        {/if}
        {#if !r.online || r.emergency}<button onclick={pick(() => openEmergency(r))}>{r.emergency ? 'Emergency access: change the time' : 'Emergency access'}</button>{/if}
        {#if r.state === 'off'}<button onclick={pick(() => act('unrevoke', r.name))}>Restore</button>{:else}<button class="danger" onclick={pick(() => ask('revoke', r.name))}>Revoke</button>{/if}
        <button class="danger" onclick={pick(() => ask('delete', r.name))}>Delete</button>
      </div>
    </details>
  {/snippet}
</ClientTable>

{#if replaced.length}
  <details class="replaced">
    <summary>{replaced.length} replaced {replaced.length === 1 ? 'certificate' : 'certificates'}</summary>
    <div class="table-wrap">
      <table>
        <thead><tr><th>Client</th><th>State</th><th>Serial</th></tr></thead>
        <tbody>
          {#each replaced as c (c.serial)}
            <tr><td>{c.notes || c.name}</td><td class="muted">{c.status === 'revoked' ? `Blocked since ${date(c.revoked_at)}` : `Until ${date(c.not_after)}`}</td><td class="mono faint serial">{c.serial}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  </details>
{/if}

<EmergencyDialog bind:open={emergency.open} client={emergency.client} />
<CheckClient bind:open={checking.open} name={checking.name} label={checking.label} />

<Dialog bind:open={createOpen} title="New client">
  <form id="create" class="form" onsubmit={create}>
    {#if formError}<div class="banner bad" role="alert">{formError}</div>{/if}
    <label class="field">
      <span>Name</span>
      <input bind:value={form.name} placeholder="e.g. alice-phone" autocomplete="off" autocapitalize="none" spellcheck="false" required />
      <span class="hint" class:bad={form.name && !nameOk}>The login and certificate name, can't be changed later. Letters, digits, dot, dash, underscore or @.</span>
    </label>
    <label class="field">
      <span>Display name (optional)</span>
      <input bind:value={form.notes} placeholder="e.g. Alice's phone" maxlength="200" autocomplete="off" />
      <span class="hint">Shown in the list instead of the login. You can change it any time.</span>
    </label>
    {#key createOpen}<Lifetime bind:days={form.validity} bind:preset={presetLife} {defaultDays} />{/key}
    {#if presetLife && Number(form.validity) !== defaultDays}
      <label class="check small"><input type="checkbox" bind:checked={form.makeDefault} /> Use this for new clients and renewals on this server</label>
    {/if}
    <label class="field">
      <span>Key passphrase (optional)</span>
      <div class="pass">
        <input type={showPass ? 'text' : 'password'} bind:value={form.passphrase} minlength="4" maxlength="1024" autocomplete="new-password" />
        <button type="button" class="btn ghost small" onclick={() => (showPass = !showPass)}>{showPass ? 'Hide' : 'Show'}</button>
      </div>
      <span class="hint">The device asks for it on every connect. Leave empty for none.</span>
    </label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (createOpen = false)}>Cancel</button>
    <button class="btn primary" form="create" type="submit" disabled={busy || !nameOk}>{busy ? 'Creating…' : 'Create client'}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={bulk.open} title="Renew {selected.size} {selected.size === 1 ? 'certificate' : 'certificates'}">
  {#if bulk.results}
    <ul class="results">
      {#each bulk.results as r (r.name)}
        <li><span class="pill {r.ok ? 'ok' : 'bad'}">{r.name}</span> <span class="small muted">{r.ok ? 'renewed' : r.error}</span></li>
      {/each}
    </ul>
    <p class="hint">Renewed devices stop working with their old profile: download the new one for each.</p>
  {:else}
    <p>New certificates are issued with the same keys. The old ones stop working, so each device needs its new profile.</p>
    <p class="small muted names">{[...selected].join(', ')}</p>
    {#key bulk.open}<Lifetime bind:days={bulk.validity} {defaultDays} />{/key}
  {/if}
  {#snippet actions()}
    {#if bulk.results}
      <button class="btn" onclick={() => (bulk.open = false)}>Done</button>
    {:else}
      <button class="btn" onclick={() => (bulk.open = false)}>Cancel</button>
      <button class="btn primary" disabled={bulk.busy} onclick={renewSelected}>{bulk.busy ? 'Renewing…' : `Renew ${selected.size}`}</button>
    {/if}
  {/snippet}
</Dialog>

<TwoFactor bind:open={twoFactor.open} name={twoFactor.name} />
<NamedNetworks bind:open={namedOpen} clients={namedClients} onsaved={load} />
<NetworkDialog bind:open={network.open} name={network.name} online={isOnline(network.name)} onsaved={load} />

<CertConfirm bind:open={confirm.open} kind={confirm.kind} name={confirm.name} ondone={load} />
<DisplayName bind:open={naming.open} name={naming.name} notes={naming.notes} onsaved={load} />
<SendProfile bind:open={mailing.open} name={mailing.name} email={emails[mailing.name] ?? ''} onsent={(to) => (emails = { ...emails, [mailing.name]: to })} />

<style>
  .head-actions { display: flex; gap: var(--space-2); flex-wrap: wrap; }
  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: var(--space-4); margin-bottom: var(--space-5); }
  .head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-3); }
  .attention { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  .bulkbar {
    position: sticky; top: 0; z-index: 5; display: flex; align-items: center; gap: var(--space-3);
    margin-bottom: var(--space-3); padding: var(--space-2) var(--space-3); border-radius: var(--radius-s); background: var(--accent-soft);
  }
  .results { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; max-height: 40vh; overflow: auto; }
  .names { max-height: 6em; overflow: auto; }

  .replaced { margin-top: var(--space-4); font-size: var(--step--1); }
  .replaced summary { cursor: pointer; color: var(--ink-2); }
  .replaced .table-wrap { margin-top: var(--space-2); }
  .serial { overflow-wrap: anywhere; }

  .form { display: grid; gap: var(--space-4); }
  .pass { display: flex; gap: var(--space-2); }
  .pass input { flex: 1; }
  .hint.bad { color: var(--bad); }
</style>

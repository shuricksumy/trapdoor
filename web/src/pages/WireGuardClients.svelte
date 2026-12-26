<script>
  import { onMount } from 'svelte';
  import { api, apiURL, poll } from '../lib/api.js';
  import { currentServer, route, setQuery, settings } from '../lib/state.svelte.js';
  import ClientTable from '../lib/ClientTable.svelte';
  import PeerConfirm from '../lib/PeerConfirm.svelte';
  import { placeMenu } from '../lib/menu.js';
  import PeerForm from '../lib/PeerForm.svelte';
  import PeerConfig from '../lib/PeerConfig.svelte';
  import { clientRows } from '../lib/client.js';
  import { loadUsage, peerAction, setNotify as saveNotify } from '../lib/clientActions.js';
  import CheckClient from '../lib/CheckClient.svelte';
  import { setClientNames } from '../lib/names.svelte.js';

  const app = currentServer()?.type === 'amneziawg' ? 'AmneziaWG' : 'WireGuard';

  let peers = $state([]);
  let loadError = $state('');
  let loaded = $state(false);
  let live = $state([]);
  let usage = $state({}); // when last seen, this month's traffic

  // Clients' email addresses (to send them their config).
  let emails = $state({});
  let notify = $state({}); // name → true: online / offline messages on
  async function setNotify(name, on) {
    if (await saveNotify(name, on)) notify = { ...notify, [name]: on || undefined };
  }

  async function load() {
    try {
      peers = await api('/peers');
      setClientNames(peers);
      api('/sessions').then((l) => (live = l.sessions), () => (live = []));
      api('/emails').then((m) => (emails = m)).catch(() => {});
      api('/notify').then((m) => (notify = m)).catch(() => {});
      loadError = '';
    } catch (e) {
      loadError = e.message;
    } finally {
      loaded = true;
    }
  }
  onMount(() => poll(load, 8000));
  onMount(() => poll(async () => (usage = { ...usage, ...(await loadUsage()) }), 120000));
  // ?edit=<name> (e.g. from the Network page) opens that client's editor once.
  let wantEdit = route.query.get('edit');
  $effect(() => {
    if (!wantEdit || !loaded) return;
    const p = peers.find((x) => x.name === wantEdit);
    wantEdit = null;
    setQuery({ edit: '' });
    if (p) peerForm.openEdit(p);
  });

  const rows = $derived(clientRows(peers, { ...usage, live, emails, notify, warnDays: settings.expiryWarnDays }));

  let peerForm = $state();
  let peerConfig = $state();
  let removing = $state({ open: false, name: '' });
  let checking = $state({ open: false, name: '' });
  const act = async (name, kind) => (await peerAction(name, kind)) && load();
  // A menu item: closes the menu, then does its thing.
  const pick = (fn) => (e) => {
    e.currentTarget.closest('details').open = false;
    fn();
  };
</script>

<header class="head">
  <div>
    <h1>Clients</h1>
    <p class="muted">One entry per device. Scan its QR code in the {app} app; open it for its traffic, connections and settings.</p>
  </div>
  <button class="btn primary" onclick={() => peerForm.openCreate()}>Add client</button>
</header>

{#if loadError}<div class="banner bad" role="alert">Could not load clients: {loadError}</div>{/if}

<ClientTable {rows} {loaded} offLabel="Disabled" empty="No clients yet. Add the first one to get a config for a phone or laptop.">
  {#snippet actions(r)}
    {@const p = r.item}
    {#if !p.disabled}<button class="btn small" onclick={() => peerConfig.show(p.name, p.own_key)} title="QR code and config of {r.label}">Config</button>{/if}
    <details class="menu" ontoggle={placeMenu}>
      <summary class="btn small ghost" aria-label="More actions for {r.label}">More</summary>
      <div class="menu-list">
        <button onclick={pick(() => (checking = { open: true, name: p.name, label: r.label }))}>Check this client</button>
        {#if !p.disabled}
          <a href={apiURL(`/peers/${encodeURIComponent(p.name)}/conf`)} download="{p.name}.conf">Download config</a>
          {#if !p.own_key}<button onclick={pick(() => peerConfig.email(p.name))}>Email the config</button>{/if}
        {/if}
        <button onclick={pick(() => peerForm.openEdit(p))}>Edit</button>
        <button onclick={pick(() => setNotify(p.name, !r.notify))}>Online / offline messages: {r.notify ? 'off' : 'on'}</button>
        <button onclick={pick(() => act(p.name, p.disabled ? 'enable' : 'disable'))}>{p.disabled ? 'Enable' : 'Disable'}</button>
        <button class="danger" onclick={pick(() => (removing = { open: true, name: p.name }))}>Delete</button>
      </div>
    </details>
  {/snippet}
</ClientTable>

<CheckClient bind:open={checking.open} name={checking.name} label={checking.label} />

<PeerForm bind:this={peerForm} {peers} onsaved={load} onadded={(p) => peerConfig.show(p.name, p.own_key)} />
<PeerConfig bind:this={peerConfig} {emails} onsent={(name, to) => (emails = { ...emails, [name]: to })} />

<PeerConfirm bind:open={removing.open} name={removing.name} ondone={load} />

<style>
  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: var(--space-4); margin-bottom: var(--space-5); }
  .head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-3); }
</style>

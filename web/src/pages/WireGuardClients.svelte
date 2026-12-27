<script>
  import { onMount } from 'svelte';
  import { api, poll } from '../lib/api.js';
  import { currentServer, readOnly, route, servers, setQuery, settings } from '../lib/state.svelte.js';
  import ClientTable from '../lib/ClientTable.svelte';
  import PeerForm from '../lib/PeerForm.svelte';
  import PeerConfig from '../lib/PeerConfig.svelte';
  import { clientRows } from '../lib/client.js';
  import ForDevice from '../lib/ForDevice.svelte';
  import { assign, wantedDevice } from '../lib/ownerActions.js';
  import { loadUsage, loadOwners } from '../lib/clientActions.js';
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
  let info = $state({}); // notes and always-on marks
  let owners = $state({}); // name → the person or place it belongs to

  async function load() {
    try {
      peers = await api('/peers');
      setClientNames(peers);
      api('/sessions').then((l) => (live = l.sessions), () => (live = []));
      api('/emails').then((m) => (emails = m)).catch(() => {});
      api('/notify').then((m) => (notify = m)).catch(() => {});
      api('/client-info').then((m) => (info = m)).catch(() => {});
    loadOwners().then((m) => (owners = m)).catch(() => {});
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

  const rows = $derived(clientRows(peers, { ...usage, live, emails, notify, info, owners, warnDays: settings.expiryWarnDays }));

  // From a device's "Add connection".
  const forDevice = wantedDevice(route.query);
  onMount(() => {
    if (forDevice && !readOnly()) peerForm.openCreate(forDevice.client);
  });
  async function added(p) {
    if (forDevice && (await assign(forDevice, [{ server: servers.current, name: p.name }]))) load();
    peerConfig.show(p.name, p.own_key);
  }

  let peerForm = $state();
  let peerConfig = $state();
</script>

<header class="head">
  <div>
    <h1>Clients</h1>
    <p class="muted">One entry per device. Scan its QR code in the {app} app; open Details for its traffic, connections and every action.</p>
  </div>
  <button class="btn primary" onclick={() => peerForm.openCreate()}>Add client</button>
</header>

{#if loadError}<div class="banner bad" role="alert">Could not load clients: {loadError}</div>{/if}

<ForDevice target={forDevice} />
<ClientTable {rows} {loaded} offLabel="Disabled" empty="No clients yet. Add the first one to get a config for a phone or laptop.">
  {#snippet actions(r)}
    {@const p = r.item}
    {#if !p.disabled}<button class="btn small" onclick={() => peerConfig.show(p.name, p.own_key)} title="QR code and config of {r.label}">Config</button>{/if}
  {/snippet}
</ClientTable>

<PeerForm bind:this={peerForm} {peers} onsaved={load} onadded={added} />
<PeerConfig bind:this={peerConfig} {emails} onsent={(name, to) => (emails = { ...emails, [name]: to })} />

<style>
  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: var(--space-4); margin-bottom: var(--space-5); }
  .head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-3); }
</style>

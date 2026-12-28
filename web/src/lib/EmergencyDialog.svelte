<script>
  // Turns emergency access on for one client of the selected OpenVPN server.
  // client: { name, label, revoked, ip }.
  import { api } from './api.js';
  import Dialog from './Dialog.svelte';
  import { emergencies, servers, toast } from './state.svelte.js';
  import { DURATIONS } from './emergency.js';

  let { open = $bindable(false), client = null } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let minutes = $state(240);
  let address = $state('');
  let allowRevoked = $state(false);
  let busy = $state(false);
  let error = $state('');
  let info = $state(null); // GET /emergency

  const other = $derived(info?.active && info.active.client !== client?.name ? info.active.client : '');
  const extend = $derived(info?.active?.client === client?.name);

  let was = false;
  $effect(() => {
    if (open && !was) {
      minutes = 240;
      address = client?.ip ?? '';
      allowRevoked = false;
      error = '';
      info = null;
      api('/emergency').then((i) => (info = i), (e) => (error = e.status === 404 ? 'This server’s node runs an older trapdoor without emergency access. Update the node.' : e.message));
    }
    was = open;
  });

  async function start(e) {
    e.preventDefault();
    busy = true;
    error = '';
    const id = servers.current;
    try {
      const st = await api('/emergency', { method: 'POST', body: { client: client.name, minutes, address: address.trim(), allow_revoked: allowRevoked } });
      if (st.active) emergencies.map[id] = st.active;
      open = false;
      toast(`Emergency access is on for ${client.label || client.name}.`);
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open title="Emergency access for {client?.label || client?.name}">
  <form id={formId} onsubmit={start}>
    <p>For an old device that is back online but refused. It is let in with the profile it has, so that you can reach it at its VPN address and install a new one.</p>
    <ul class="small muted">
      <li>Only this client, and only from its own internet address. Its password and ciphers are not checked, and an expired certificate is accepted.</li>
      <li>You can open the device (web page, SSH). It cannot open connections itself.</li>
      <li>It ends by itself. Everybody else connects as always.</li>
    </ul>
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
    {#if info && !info.available}
      <div class="banner warn">{info.reason}</div>
    {:else if other}
      <div class="banner warn">Emergency access is on for {other}. End it first: one device at a time.</div>
    {/if}
    <label class="field">
      <span>{extend ? 'From now on for' : 'For'}</span>
      <select bind:value={minutes}>
        {#each DURATIONS as d (d.minutes)}<option value={d.minutes}>{d.label}</option>{/each}
      </select>
    </label>
    <label class="field">
      <span>The device's internet address (optional)</span>
      <input bind:value={address} placeholder="203.0.113.7" inputmode="decimal" autocomplete="off" />
      <span class="hint">{client?.ip ? 'From its last attempt. If it changes, trapdoor follows it.' : 'Leave empty if you do not know it: trapdoor finds it when the device tries to connect.'}</span>
    </label>
    {#if client?.revoked}
      <label class="check revoked"><input type="checkbox" bind:checked={allowRevoked} /><span><strong>Let it in although it is revoked.</strong> Somebody revoked this client. If the device was lost or stolen, whoever has it now gets in too.</span></label>
    {/if}
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} disabled={busy || !info?.available || !!other || (client?.revoked && !allowRevoked)}>{busy ? 'Turning on…' : extend ? 'Set the time' : 'Turn on'}</button>
  {/snippet}
</Dialog>

<style>
  form { display: grid; gap: var(--space-4); }
  ul { margin: 0; padding-left: 1.2em; display: grid; gap: 4px; }
  .field { display: grid; gap: var(--space-1); }
  .field > span:first-child { font-weight: 500; }
  .hint { font-size: var(--step--1); font-weight: 400; color: var(--ink-2); }
  .check { display: flex; gap: var(--space-2); align-items: flex-start; }
  .revoked { padding: var(--space-3); border-radius: var(--radius-s); background: var(--warn-soft); font-size: var(--step--1); }
</style>

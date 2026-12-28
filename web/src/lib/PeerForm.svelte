<script>
  // Add WireGuard / AmneziaWG clients (one or several), or edit one: call
  // openCreate() or openEdit(peer) on the component.
  import { api } from './api.js';
  import { currentServer, toast } from './state.svelte.js';
  import Dialog from './Dialog.svelte';

  let { peers = [], onsaved = async () => {}, onadded = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice

  // Add (one or several) and edit: one form. Empty settings use the
  // server's client defaults (shown as placeholders).
  let defaults = $state(null);
  let formOpen = $state(false);
  let mode = $state('add'); // add | bulk | edit
  let editing = $state('');
  let form = $state({});
  let busy = $state(false);
  let formError = $state('');
  const list = (v) => v.split(/[\s,]+/).filter(Boolean);
  const nameOk = $derived(/^[A-Za-z0-9][A-Za-z0-9_.@-]{0,63}$/.test(mode === 'bulk' ? `${form.prefix}-1` : form.name ?? ''));

  // Free addresses of the subnet for the address field's suggestions.
  const freeAddrs = $derived.by(() => {
    const sub = currentServer()?.subnet;
    if (!sub) return [];
    const [base, bits] = sub.split('/');
    const n = base.split('.').reduce((a, o) => a * 256 + Number(o), 0);
    const size = 2 ** (32 - Number(bits));
    const used = new Set(peers.map((p) => p.address));
    const out = [];
    for (let i = 2; i < size - 1 && out.length < 30; i++) {
      const v = n + i;
      const ip = [v >>> 24, (v >>> 16) & 255, (v >>> 8) & 255, v & 255].join('.');
      if (!used.has(ip)) out.push(ip);
    }
    return out;
  });

  async function loadDefaults() {
    try {
      defaults = await api('/settings');
    } catch {
      defaults = null;
    }
  }

  function blank() {
    return { name: '', prefix: 'guest', count: 5, notes: '', address: '', ownKey: false, publicKey: '', psk: defaults?.psk ?? true,
      lan: '', dns: '', allowed: '', mtu: '', keepalive: '', until: '' };
  }

  export async function openCreate(name = '') {
    await loadDefaults();
    mode = 'add';
    form = { ...blank(), name };
    formError = '';
    formOpen = true;
  }

  export async function openEdit(p) {
    await loadDefaults();
    mode = 'edit';
    editing = p.name;
    form = { ...blank(), notes: p.notes ?? '', address: p.address, psk: p.preshared_key, lan: (p.lan ?? []).join(', '),
      dns: (p.dns ?? []).join(', '), allowed: (p.allowed_ips ?? []).join(', '), mtu: p.mtu || '',
      keepalive: p.keepalive ?? '', until: p.expires_at ? localDate(p.expires_at) : '' };
    formError = '';
    formOpen = true;
  }

  // The end date is the end of that day, in this browser's time zone.
  const localDate = (t) => {
    const d = new Date(t);
    return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10);
  };
  const today = localDate(new Date());

  function settingsBody() {
    // bulk clients get no display name (it would be the same for all)
    const b = { notes: mode === 'bulk' ? '' : form.notes.trim() };
    if (form.until) b.expires_at = new Date(form.until + 'T23:59:59').toISOString();
    if (form.dns.trim()) b.dns = list(form.dns);
    if (form.allowed.trim()) b.allowed_ips = list(form.allowed);
    if (form.mtu) b.mtu = Number(form.mtu);
    if (form.keepalive !== '' && form.keepalive !== null) b.keepalive = Number(form.keepalive);
    return b;
  }

  async function submit(e) {
    e.preventDefault();
    busy = true;
    formError = '';
    try {
      if (mode === 'edit') {
        const body = { settings: settingsBody(), psk: form.psk, lan: list(form.lan) };
        if (form.address.trim()) body.address = form.address.trim();
        await api(`/peers/${encodeURIComponent(editing)}`, { method: 'PUT', body });
        formOpen = false;
        toast(`Saved ${editing}. Its device needs the new config if its settings changed.`);
        await onsaved();
        return;
      }
      if (mode === 'bulk') {
        const added = await api('/peers/bulk', { method: 'POST', body: { prefix: form.prefix.trim(), count: Number(form.count), psk: form.psk, ...settingsBody() } });
        formOpen = false;
        toast(`Added ${added.length} clients: ${added.map((p) => p.name).join(', ')}.`);
        await onsaved();
        return;
      }
      const body = { name: form.name, psk: form.psk, ...settingsBody() };
      if (form.address.trim()) body.address = form.address.trim();
      if (form.ownKey) body.public_key = form.publicKey.trim();
      const lan = list(form.lan);
      if (lan.length) body.lan = lan;
      const p = await api('/peers', { method: 'POST', body });
      formOpen = false;
      toast(`Added ${p.name}. ${p.own_key ? 'Put its private key into the config on the device.' : 'Scan the QR code or download the config to set up the device.'}`);
      await onsaved();
      onadded(p);
    } catch (err) {
      formError = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open={formOpen} title={mode === 'edit' ? `Edit ${editing}` : 'Add clients'}>
  <form id={formId} class="form" onsubmit={submit}>
    {#if formError}<div class="banner bad" role="alert">{formError}</div>{/if}
    {#if mode !== 'edit'}
      <div class="seg" role="radiogroup" aria-label="How many">
        <button type="button" role="radio" aria-checked={mode === 'add'} class:on={mode === 'add'} onclick={() => (mode = 'add')}>One client</button>
        <button type="button" role="radio" aria-checked={mode === 'bulk'} class:on={mode === 'bulk'} onclick={() => (mode = 'bulk')}>Several at once</button>
      </div>
    {/if}

    {#if mode === 'bulk'}
      <div class="grid2">
        <label class="field">
          <span>Name prefix</span>
          <input bind:value={form.prefix} autocomplete="off" autocapitalize="none" spellcheck="false" required />
          <span class="hint" class:bad={form.prefix && !nameOk}>Named {form.prefix || 'guest'}-1, -2, … on the next free addresses.</span>
        </label>
        <label class="field">
          <span>How many</span>
          <input type="number" bind:value={form.count} min="1" max="250" required />
        </label>
      </div>
    {:else if mode === 'add'}
      <label class="field">
        <span>Name</span>
        <input bind:value={form.name} placeholder="e.g. alice-phone" autocomplete="off" autocapitalize="none" spellcheck="false" required />
        <span class="hint" class:bad={form.name && !nameOk}>Letters, digits, dot, dash, underscore or @. Starts with a letter or digit.</span>
      </label>
    {/if}

    {#if mode !== 'bulk'}
      <label class="field">
        <span>Display name (optional)</span>
        <input bind:value={form.notes} placeholder="e.g. Alice's phone" maxlength="200" autocomplete="off" />
        <span class="hint">Shown on every page instead of the config name. You can change it any time.</span>
      </label>
    {/if}

    <label class="field">
      <span>Works until (optional)</span>
      <span class="until">
        <input type="date" bind:value={form.until} min={mode === 'edit' ? undefined : today} />
        {#if form.until}<button type="button" class="btn small ghost" onclick={() => (form.until = '')}>No end date</button>{/if}
      </span>
      <span class="hint">E.g. for a guest: after that day {mode === 'bulk' ? 'these clients are' : 'the client is'} taken off the server and cannot connect. Empty: no end date.</span>
    </label>

    {#if mode !== 'bulk'}
      <label class="field">
        <span>VPN address</span>
        <input bind:value={form.address} list="free-addrs" class="mono" placeholder={mode === 'edit' ? '' : `next free (${freeAddrs[0] ?? '–'})`} autocomplete="off" spellcheck="false" />
        <datalist id="free-addrs">{#each freeAddrs as a (a)}<option value={a}></option>{/each}</datalist>
        <span class="hint">{mode === 'edit' ? 'Change it to move the client; its device needs the new config.' : 'Empty: the next free one. Type or pick a free address.'}</span>
      </label>
    {/if}

    {#if mode === 'add'}
      <fieldset class="box">
        <legend>Keys</legend>
        <label class="choice"><input type="radio" bind:group={form.ownKey} value={false} /><span>Make a key pair here: the config and QR code are ready to use</span></label>
        <label class="choice"><input type="radio" bind:group={form.ownKey} value={true} /><span>Use the device's own public key: its private key never leaves the device</span></label>
        {#if form.ownKey}
          <input bind:value={form.publicKey} class="mono" placeholder="public key (wg pubkey)" autocomplete="off" spellcheck="false" required />
        {/if}
      </fieldset>
    {/if}

    <label class="check">
      <input type="checkbox" bind:checked={form.psk} />
      <span>Preshared key <span class="hint">an extra layer of encryption (against future quantum computers)</span></span>
    </label>

    {#if mode !== 'bulk'}
      <label class="field">
        <span>Networks behind this client (optional)</span>
        <input bind:value={form.lan} placeholder="e.g. 192.168.50.0/24" autocomplete="off" spellcheck="false" />
        <span class="hint">For a router or site-to-site link. Separate several with commas.</span>
      </label>
    {/if}

    <details class="adv" open={mode === 'edit' && !!(form.dns || form.allowed || form.mtu || form.keepalive !== '')}>
      <summary>Config settings for this client</summary>
      <p class="hint">Empty: the server's defaults (change those on the Overview page).</p>
      <div class="grid2">
        <label class="field">
          <span>DNS</span>
          <input bind:value={form.dns} placeholder={defaults?.dns?.join(', ') || 'none'} autocomplete="off" spellcheck="false" />
        </label>
        <label class="field">
          <span>Allowed IPs</span>
          <input bind:value={form.allowed} placeholder={defaults?.allowed_ips?.join(', ') ?? ''} autocomplete="off" spellcheck="false" />
          <span class="hint">What the device sends through the VPN.</span>
        </label>
        <label class="field">
          <span>MTU</span>
          <input type="number" bind:value={form.mtu} min="1280" max="9000" placeholder={defaults?.mtu ? String(defaults.mtu) : 'automatic'} />
        </label>
        <label class="field">
          <span>Keepalive (seconds)</span>
          <input type="number" bind:value={form.keepalive} min="0" max="600" placeholder={String(defaults?.keepalive ?? 25)} />
          <span class="hint">0 turns it off.</span>
        </label>
      </div>
    </details>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (formOpen = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy || (mode !== 'edit' && !nameOk) || (mode === 'add' && form.ownKey && !form.publicKey.trim())}>
      {busy ? 'Saving…' : mode === 'edit' ? 'Save' : mode === 'bulk' ? `Add ${form.count || ''} clients` : 'Add client'}
    </button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: var(--space-4); }
  .grid2 { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-3); align-items: start; }
  .seg { display: inline-flex; gap: 2px; padding: 2px; background: var(--sunken); border-radius: 8px; justify-self: start; }
  .seg button { border: 0; background: none; padding: 6px 12px; border-radius: 6px; font: inherit; color: var(--ink-2); cursor: pointer; }
  .seg button.on { background: var(--surface); color: var(--ink); box-shadow: inset 0 0 0 1px var(--line); }
  .box { border: 1px solid var(--line); border-radius: 10px; padding: var(--space-3); margin: 0; display: grid; gap: var(--space-2); }
  .box legend { padding: 0 var(--space-1); font-weight: 600; }
  .choice, .check { display: flex; gap: var(--space-2); align-items: flex-start; }
  .choice input, .check input { margin-top: 3px; }
  .adv summary { cursor: pointer; color: var(--ink-2); font-weight: 500; }
  .adv[open] summary { margin-bottom: var(--space-2); }
  .warn-text { color: var(--warn); }
  .hint.bad { color: var(--bad); }
  .until { display: flex; gap: var(--space-2); align-items: center; }
  @media (max-width: 760px) { .grid2 { grid-template-columns: 1fr; } }
</style>

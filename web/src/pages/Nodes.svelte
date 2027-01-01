<script>
  import AdminNav from '../lib/AdminNav.svelte';
  import { listenText, relative } from '../lib/format.js';
  import { api, poll, reloadServers } from '../lib/api.js';
  import { navigate, readOnly, selectServer, servers, settings, toast } from '../lib/state.svelte.js';
  import SetupFiles from '../lib/SetupFiles.svelte';
  import { newSecrets, nodeFiles, vpnDefaults } from '../lib/nodeSetup.js';
  // The repository's compose file for a node, built in (the configurator uses it too).
  import remoteCompose from '../../../docker-compose.remote.yml?raw';
  import PurposeDialog from '../lib/PurposeDialog.svelte';
  import LocationDialog from '../lib/LocationDialog.svelte';
  import GeoSettings from '../lib/GeoSettings.svelte';
  import Dialog from '../lib/Dialog.svelte';
  import WebKeyCard from '../lib/WebKeyCard.svelte';
  import { keyBadges, keyState } from '../lib/webKey.js';
  import { machines, typeNames } from '../lib/location.js';
  import { vpnSilentText } from '../lib/home.js';

  // Machines › nodes › VPN servers, and adding a node.
  let loadError = $state('');
  async function load() {
    try {
      await reloadServers();
      loadError = '';
    } catch (e) {
      loadError = e.message;
    }
  }
  $effect(() => poll(load, 10_000));
  let about = $state({}); // node → what it is for
  const loadAbout = () => api('/node-descriptions').then((m) => (about = m), () => {});
  $effect(() => void loadAbout());
  let purpose = $state();
  let locate = $state();

  const groups = $derived(machines());

  // This web UI's key, which nodes check.
  let key = $state(null);
  let keyError = $state('');
  const loadKey = () => api('/nodes/key').then((k) => ((key = k), (keyError = '')), (e) => (keyError = e.message));
  $effect(() => void loadKey());
  const keyChanged = () => Promise.all([loadKey(), load()]);
  let giving = $state('');
  async function giveKey(name) {
    giving = name;
    try {
      await api(`/nodes/${encodeURIComponent(name)}/key`, { method: 'POST' });
      toast(`Node ${name} checks this web UI's key from its next connection on.`);
      await load();
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      giving = '';
    }
  }
  const serversOn = (key) => servers.list.filter((s) => (s.host ?? '') === key);

  function open(s) {
    selectServer(s.id);
    navigate('/overview');
  }

  // Add a node. out: it connects to this web UI, nothing to open there. in:
  // this web UI connects to it, with a join token or added by hand. With a
  // token the page also writes the node's docker-compose.yml and .env.
  let connect = $state('out');
  let byHand = $state(false);
  const hand = $derived(connect === 'in' && byHand);
  let t = $state({ name: '', hours: 24, machine: '', url: '', joinUrl: location.origin, vpn: vpnDefaults() });
  let made = $state(null); // { token, name, expires_at }
  let secrets = $state(newSecrets((b) => crypto.getRandomValues(b)));
  let busy = $state(false);
  let error = $state('');
  const nameRe = /^[a-z][a-z0-9-]{0,30}$/;

  // The files, or what is missing: checked before the token exists with a stand-in token.
  const setup = $derived(
    nodeFiles({ ...t, connect, name: made ? made.name : t.name, token: made?.token ?? 'tdj_' + 'x'.repeat(32), webKey: key?.fingerprint, version: settings.version, vpn: { ...t.vpn } }, remoteCompose, secrets),
  );
  const err = $derived({ ...setup.errors, url: setup.errors.nodeUrl ?? setup.errors.agentPort });
  const ready = $derived(Object.keys(setup.errors).length === 0 && !!key); // never files without the key

  async function makeToken(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      secrets = newSecrets((b) => crypto.getRandomValues(b));
      made = await api('/nodes/tokens', { method: 'POST', body: { name: t.name.trim(), hours: Number(t.hours) } });
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  let f = $state({ name: '', url: '', token: '', fingerprint: '' });
  const nameOk = $derived(nameRe.test(f.name));
  async function add(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const st = await api('/nodes', { method: 'POST', body: { ...f, name: f.name.trim(), url: f.url.trim(), fingerprint: f.fingerprint.trim() } });
      toast(`Added node ${st.name}. Its servers are in the server list.`);
      f = { name: '', url: '', token: '', fingerprint: '' };
      await load();
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  let removing = $state({ open: false, name: '', busy: false });
  async function remove() {
    removing.busy = true;
    try {
      await api(`/nodes/${encodeURIComponent(removing.name)}`, { method: 'DELETE' });
      toast(`Removed node ${removing.name}. Its servers keep running there.`);
      removing.open = false;
      await load();
    } catch (err) {
      toast(err.message, 'bad');
    } finally {
      removing.busy = false;
    }
  }

  // "since 14:32" today, else with the date.
  function since(iso) {
    const d = new Date(iso);
    return d.toDateString() === new Date().toDateString() ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : d.toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
  }

  const typeLabel = (s) => typeNames[s.type] ?? s.type;

  // "vpn-main: OpenVPN, WireGuard, AmneziaWG": the types each container runs.
  function byContainer(map) {
    const out = new Map();
    for (const t of ['openvpn', 'wireguard', 'amneziawg']) {
      if (!(t in map)) continue;
      const c = map[t] || '';
      out.set(c, [...(out.get(c) ?? []), typeNames[t]]);
    }
    return [...out];
  }

  function serverState(s) {
    if (s.stopped) return { key: 'off', label: 'Stopped' };
    if (s.type === 'openvpn') {
      if (!s.pki_ready) return { key: 'warn', label: 'Not set up' };
      return s.openvpn_version ? { key: 'ok', label: 'Running' } : { key: 'bad', label: 'Not running' };
    }
    return s.running ? { key: 'ok', label: 'Running' } : { key: 'bad', label: 'Not running' };
  }
</script>

<AdminNav />
<header class="head">
  <h1>Nodes</h1>
  <p class="muted">
    A <strong>node</strong> is a trapdoor agent with its VPN container: it runs VPN servers of any type. A <strong>machine</strong> can
    have several nodes, e.g. one per network. This web UI manages the servers on all of them.
  </p>
</header>

<div class="legend small" aria-hidden="true">
  <span class="lv machine">Machine</span><span class="arrow">›</span><span class="lv nd">Node · container</span><span class="arrow">›</span><span class="lv server">VPN server</span>
</div>

{#if loadError}<div class="banner bad" role="alert">Could not load the nodes: {loadError}</div>{/if}

<WebKeyCard {key} error={keyError} nodes={groups.flatMap((m) => m.nodes)} onchange={keyChanged} />

{#each groups as m (m.machine)}
  <section class="panel machine-panel">
    <div class="panel-head">
      <h2><span class="tag">Machine</span> {m.machine}</h2>
      <span class="muted small">{m.nodes.length} {m.nodes.length === 1 ? 'node' : 'nodes'}</span>
    </div>
    <div class="nodes">
      {#each m.nodes as n (n.key)}
        {@const list = serversOn(n.key)}
        {@const ks = keyState(key, n)}
        <article class="node" class:down={!!n.error}>
          <div class="node-head">
            <div class="what">
              <strong><span class="tag">Node</span> {n.name}</strong>
              {#if about[n.key]}<span class="small about">{about[n.key]}</span>{/if}
              {#if !readOnly()}<button class="why small" aria-label="Description of node {n.name}" onclick={() => purpose.editNode({ host: n.key, name: n.name, description: about[n.key] })}>{about[n.key] ? 'Change description' : 'What is it for?'}</button><button class="why small" aria-label="Location of node {n.name}" onclick={() => locate.edit('node', n.key, `node ${n.name}`)}>Location on the map</button>{/if}
              {#if n.own}
                <span class="faint small">With this web UI</span>
              {:else if n.connects && n.error}
                <span class="bad small">Not connected{n.lastSeen ? `, last seen ${relative(n.lastSeen)}` : ''}. It connects to this web UI by itself; its VPN servers may still be running.</span>
              {:else if n.connects}
                <span class="faint small">Connects to this web UI{n.connectedSince ? ` · since ${since(n.connectedSince)}` : ''}{n.version ? ` · trapdoor ${n.version}` : ''}</span>
              {:else if n.error}
                <span class="bad small">Not reachable: {n.error}</span>
              {:else}
                <span class="faint small mono">{n.url}{n.version ? ` · trapdoor ${n.version}` : ''}</span>
              {/if}
              {#if keyBadges[ks]}
                <span class="check-key"><span class="pill {keyBadges[ks].pill}" title={keyBadges[ks].title}>{keyBadges[ks].label}</span>
                  {#if ks !== 'current' && !readOnly()}<button class="btn small" disabled={giving === n.name} onclick={() => giveKey(n.name)}>{ks === 'off' ? 'Turn the check on' : 'Give it the new key'}</button>{/if}</span>
              {/if}
            </div>
            {#if !n.own}
              <button class="btn small ghost danger" onclick={() => (removing = { open: true, name: n.name, busy: false })}>Remove</button>
            {/if}
          </div>
          {#if n.silentSince && !n.error}
            <p class="bad small" role="alert">{vpnSilentText(n.name, n.silentSince)}</p>
          {/if}
          {#if n.containers}
            {#each byContainer(n.containers) as [c, types] (c)}
              <p class="small runs"><span class="tag">Container</span> <span class="mono">{c || '–'}</span>: {types.join(', ')}</p>
            {/each}
          {/if}
          {#if list.length}
            <ul class="servers">
              {#each list as s (s.id)}
                <li>
                  <button class="link" onclick={() => open(s)}>
                    <strong>{s.name}</strong>
                    <span class="faint small">{typeLabel(s)}{s.listen_port ? ` · ${listenText(s.proto, s.listen_port)}` : ''}</span>
                  </button>
                  <span class="pill {serverState(s).key}">{serverState(s).label}</span>
                </li>
              {/each}
            </ul>
          {:else}
            <p class="small muted">{n.error ? 'Its servers are not shown while it does not answer.' : 'No VPN servers yet.'}</p>
          {/if}
          {#if !n.error}
            <a class="small" href="/servers/new?node={encodeURIComponent(n.key)}">Add a server on this node</a>
          {/if}
        </article>
      {/each}
    </div>
  </section>
{/each}

<section class="panel add admin-only">
  <div class="panel-head"><h2>Add a node</h2></div>
  <div class="panel-body grid-form">
    <fieldset class="how">
      <legend>How is it connected?</legend>
      <label><input type="radio" bind:group={connect} value="out" disabled={!!made} onchange={() => (error = '')} />
        <span><strong>The node connects to this web UI</strong><span class="muted small">Recommended. Nothing but its VPN ports has to be open there. The node must reach this web UI over HTTPS.</span></span></label>
      <label><input type="radio" bind:group={connect} value="in" disabled={!!made} onchange={() => (error = '')} />
        <span><strong>This web UI connects to the node</strong><span class="muted small">For a web UI without an HTTPS address, or machines in one private network. The agent's port must be reachable from here, and only from here.</span></span></label>
    </fieldset>
    {#if connect === 'in'}
      <div class="seg" role="radiogroup" aria-label="How to add it">
        <button type="button" role="radio" aria-checked={!byHand} class:on={!byHand} onclick={() => ((byHand = false), (error = ''))}>With a join token</button>
        <button type="button" role="radio" aria-checked={byHand} class:on={byHand} onclick={() => ((byHand = true), (error = ''))}>By hand</button>
      </div>
    {/if}
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}

    {#if !hand}
      <p class="muted small">
        Describe the new node: this page makes a one-time join token and writes the node's <code>docker-compose.yml</code> and
        <code>.env</code>, with fresh secrets made in this browser. Copy them to the other machine and start it: the node shows up here
        by itself. Nodes in this web UI's own compose file join with <code>TD_JOIN_SECRET</code> instead.
      </p>
      <form class="grid-form" onsubmit={makeToken}>
        <div class="grid">
          <label class="field">
            <span>Node name</span>
            <input bind:value={t.name} placeholder="e.g. vps" maxlength="31" autocomplete="off" autocapitalize="none" spellcheck="false" disabled={!!made} />
            <span class={{ hint: true, bad: t.name && err.node }}>{t.name && err.node ? err.node : 'Lower-case letters, digits and dashes.'}</span>
          </label>
          <label class="field">
            <span>Machine</span>
            <input bind:value={t.machine} placeholder="e.g. vps-frankfurt" autocomplete="off" spellcheck="false" />
            <span class={{ hint: true, bad: err.machine }}>{err.machine ?? 'Nodes with the same machine name are shown together.'}</span>
          </label>
          {#if connect === 'in'}
          <label class="field">
            <span>Node address</span>
            <input bind:value={t.url} placeholder="https://203.0.113.5:9443" class="mono" autocomplete="off" autocapitalize="none" spellcheck="false" />
            <span class={{ hint: true, bad: t.url && err.url }}>{t.url && err.url ? err.url : "How this web UI reaches the node's agent; its port is the agent's."}</span>
          </label>
          {/if}
          <label class="field">
            <span>This web UI's address</span>
            <input bind:value={t.joinUrl} class="mono" autocomplete="off" autocapitalize="none" spellcheck="false" />
            <span class={{ hint: true, bad: err.joinUrl }}>{err.joinUrl ?? (connect === 'out' ? 'The node connects here. A login page in front must let /api/v1/nodes/connect through.' : 'How the node reaches this web UI (HTTPS). A login page in front must let /api/v1/nodes/connect through.')}</span>
          </label>
        </div>
        <fieldset class="vpn">
          <legend>VPN servers on the node</legend>
          <div class="grid three">
            <label class="field">
              <span>OpenVPN port</span>
              <input bind:value={t.vpn.ovpnPort} inputmode="numeric" />
            </label>
            <label class="field">
              <span>Protocol</span>
              <select bind:value={t.vpn.ovpnProto}><option value="udp">UDP</option><option value="tcp">TCP</option><option value="both">UDP + TCP</option></select>
            </label>
            <label class="field">
              <span>Join token valid for</span>
              <select bind:value={t.hours} disabled={!!made}>
                <option value={1}>1 hour</option>
                <option value={24}>1 day</option>
                <option value={168}>7 days</option>
              </select>
            </label>
          </div>
          {#if err.ovpnPort}<span class="hint bad">{err.ovpnPort}</span>{/if}
          <div class="checks">
            <label class="check"><input type="checkbox" bind:checked={t.vpn.wg} /> WireGuard</label>
            {#if t.vpn.wg}<label class="inline">UDP port <input bind:value={t.vpn.wgPort} inputmode="numeric" /></label>{/if}
          </div>
          {#if err.wgPort}<span class="hint bad">{err.wgPort}</span>{/if}
          <div class="checks">
            <label class="check"><input type="checkbox" bind:checked={t.vpn.awg} /> AmneziaWG</label>
            {#if t.vpn.awg}<label class="inline">UDP port <input bind:value={t.vpn.awgPort} inputmode="numeric" /></label>{/if}
          </div>
          {#if err.awgPort}<span class="hint bad">{err.awgPort}</span>{/if}
          <label class="check"><input type="checkbox" bind:checked={t.vpn.nat} /> NAT for VPN clients <span class="faint small">(off only if a router routes the VPN subnets)</span></label>
        </fieldset>
        <div class="actions">
          {#if made}<button class="btn" type="button" onclick={() => (made = null)}>Start over</button>{/if}
          <button class="btn primary" type="submit" disabled={busy || !ready || !!made}>{busy ? 'Making…' : 'Make the join token and files'}</button>
        </div>
      </form>
      {#if made}
        <div class="made">
          <p class="small">
            Join token for <strong>{made.name}</strong>, valid until {new Date(made.expires_at).toLocaleString()}, works once. It is in the
            <code>.env</code> below and shown only now; changes above update the files.
          </p>
          {#if ready}
            <SetupFiles files={setup.files} steps={setup.steps} />
          {:else}
            <div class="banner warn">Fix the fields above to get the files.</div>
          {/if}
          <p class="faint small">The node shows up here within a minute of starting.</p>
        </div>
      {/if}
    {:else}
      <p class="muted small">
        For an agent started without a join token. Its log and <code>docker compose exec agent trapdoor agent-cert</code> show the
        fingerprint. Allow the agent port only from this machine.
      </p>
      <form class="grid-form" onsubmit={add}>
        <div class="grid">
          <label class="field">
            <span>Node name</span>
            <input bind:value={f.name} placeholder="e.g. vps" maxlength="31" autocomplete="off" autocapitalize="none" spellcheck="false" required />
            <span class="hint" class:bad={f.name && !nameOk}>Lower-case letters, digits and dashes. Part of its servers' ids.</span>
          </label>
          <label class="field">
            <span>Agent address</span>
            <input bind:value={f.url} placeholder="https://203.0.113.5:9443" class="mono" autocomplete="off" autocapitalize="none" spellcheck="false" required />
          </label>
        </div>
        <label class="field">
          <span>Agent token</span>
          <input type="password" bind:value={f.token} autocomplete="off" required />
          <span class="hint">TD_AGENT_TOKEN from that node's .env.</span>
        </label>
        <label class="field">
          <span>Certificate fingerprint</span>
          <input bind:value={f.fingerprint} placeholder="sha256:…" class="mono" autocomplete="off" spellcheck="false" required />
          <span class="hint">Only an agent with exactly this certificate is trusted.</span>
        </label>
        <div class="actions">
          <button class="btn primary" type="submit" disabled={busy || !nameOk}>{busy ? 'Connecting…' : 'Add node'}</button>
        </div>
      </form>
    {/if}
  </div>
</section>

<PurposeDialog bind:this={purpose} onsaved={loadAbout} />
<LocationDialog bind:this={locate} />
<GeoSettings />
<Dialog bind:open={removing.open} title="Remove node {removing.name}?">
  <p>trapdoor stops managing it. Its VPN servers keep running there, and their traffic history stays here. A node with a join token or secret in its settings joins again when it restarts.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (removing.open = false)}>Cancel</button>
    <button class="btn danger solid" disabled={removing.busy} onclick={remove}>{removing.busy ? 'Removing…' : 'Remove node'}</button>
  {/snippet}
</Dialog>

<style>
  .head { margin-bottom: var(--space-3); }
  .head p { margin-top: var(--space-1); max-width: 760px; }
  .legend { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; margin-bottom: var(--space-5); color: var(--ink-2); }
  .lv { white-space: nowrap; padding: 2px 10px; border-radius: 999px; border: 1px solid var(--line); }
  .lv.machine { background: var(--sunken); font-weight: 600; }
  .lv.nd { border-style: dashed; }
  .arrow { color: var(--ink-3); }
  .panel { margin-bottom: var(--space-5); }
  .add { max-width: 760px; }
  .panel-head { display: flex; justify-content: space-between; align-items: baseline; gap: var(--space-3); }
  .tag { font-size: var(--step--1); font-weight: 500; color: var(--ink-3); text-transform: uppercase; letter-spacing: 0.04em; margin-right: 4px; }
  .nodes { display: grid; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); gap: var(--space-3); padding: var(--space-3) var(--space-4) var(--space-4); }
  .node { border: 1px dashed var(--line); border-radius: 10px; padding: var(--space-3); display: grid; gap: var(--space-2); align-content: start; min-width: 0; }
  .node.down { border-color: var(--bad); }
  .node-head { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-2); }
  .what { display: grid; gap: 2px; min-width: 0; }
  .what span { overflow-wrap: anywhere; }
  .about { color: var(--accent); }
  .why { justify-self: start; padding: 0; border: 0; background: none; color: var(--ink-3); font: inherit; font-size: 12px; text-decoration: underline; cursor: pointer; }
  .check-key { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); margin-top: 4px; }
  .runs { margin: 0; color: var(--ink-2); }
  .servers { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-1); }
  .servers li { display: flex; justify-content: space-between; align-items: center; gap: var(--space-2); padding: var(--space-2); border: 1px solid var(--line); border-radius: 8px; }
  .link { background: none; border: 0; padding: 0; color: var(--ink); font: inherit; cursor: pointer; text-align: left; display: grid; min-width: 0; }
  .link:hover strong { text-decoration: underline; }
  .bad { color: var(--bad); }
  .btn.danger { color: var(--bad); }
  .grid-form { display: grid; gap: var(--space-4); }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-4); align-items: start; }
  .hint.bad { color: var(--bad); }
  .actions { display: flex; justify-content: flex-end; }
  .how { margin: 0; padding: 0; border: 0; display: grid; gap: var(--space-2); }
  .how legend { padding: 0; margin-bottom: var(--space-2); font-weight: 600; }
  .how label { display: flex; gap: var(--space-3); align-items: flex-start; padding: var(--space-3); border: 1px solid var(--line); border-radius: 8px; cursor: pointer; }
  .how label:has(input:checked) { border-color: var(--accent); }
  .how input { flex: none; align-self: flex-start; width: 16px; height: 16px; min-height: 0; margin: 4px 0 0; }
  .how label > span { display: grid; gap: 2px; }
  .seg { display: inline-flex; border: 1px solid var(--line); border-radius: 999px; padding: 2px; justify-self: start; }
  .seg button { background: none; border: 0; padding: 6px 14px; border-radius: 999px; color: var(--ink-2); font: inherit; cursor: pointer; }
  .seg button.on { background: var(--surface); color: var(--ink); font-weight: 600; box-shadow: 0 0 0 1px var(--accent); }
  .made { display: grid; gap: var(--space-2); min-width: 0; }
  .add, .add .panel-body, .grid-form > * { min-width: 0; }
  .actions { gap: var(--space-2); }
  .vpn { margin: 0; padding: var(--space-3) var(--space-4); border: 1px solid var(--line); border-radius: 8px; display: grid; gap: var(--space-2); }
  .vpn legend { padding: 0 var(--space-1); font-weight: 600; }
  .grid.three { grid-template-columns: 1fr 1fr 1fr; }
  .checks { display: flex; align-items: center; gap: var(--space-4); min-height: 36px; flex-wrap: wrap; }
  .check { display: flex; align-items: center; gap: var(--space-2); cursor: pointer; }
  .inline { display: flex; align-items: center; gap: var(--space-2); color: var(--ink-2); }
  .inline input { width: 100px; }
  @media (max-width: 600px) {
    .grid, .grid.three { grid-template-columns: 1fr; }
    .nodes { grid-template-columns: 1fr; padding: var(--space-3); }
  }
</style>

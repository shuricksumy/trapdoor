<script>
  import Fold from '../lib/Fold.svelte';
  import { onMount, tick } from 'svelte';
  import { api, loadSummaries, poll, reloadServers } from '../lib/api.js';
  import { toast, route, setQuery, navigate, servers, selectServer, currentServer, readOnly, summaryOf } from '../lib/state.svelte.js';
  import { dateTime, listenText } from '../lib/format.js';
  import { lineDiff } from '../lib/diff.js';
  import Dialog from '../lib/Dialog.svelte';
  import ServerBackup from '../lib/ServerBackup.svelte';
  import ServerScripts from '../lib/ServerScripts.svelte';
  import ClientTemplate from '../lib/ClientTemplate.svelte';
  import PKISettings from '../lib/PKISettings.svelte';
  import { nodeOf, where } from '../lib/location.js';
  import { isGroup } from '../lib/group.js';
  import GroupCard from '../lib/GroupCard.svelte';

  let cfg = $state(null); // last loaded server config
  let loadError = $state('');
  // A read-only account does not get the texts (a key may be in them).
  let tab = $state((!readOnly() && route.query.get('tab')) || 'settings');
  $effect(() => setQuery({ tab: tab === 'settings' ? '' : tab }));

  let form = $state(null); // settings being edited
  let raw = $state(''); // raw text being edited
  let preview = $state(null); // { raw, problems, diff, source }
  let busy = $state(false);
  let saveError = $state('');

  // Servers added in trapdoor can be removed; the first one cannot.
  const removable = $derived(!!servers.current && servers.current !== 'openvpn' && !currentServer()?.group);

  // A group: this server and others with the same clients.
  const sum = $derived(summaryOf(servers.current));
  const grouped = $derived(isGroup(sum ?? currentServer()));
  onMount(() => poll(loadSummaries, 10000));
  let card = $state();
  let making = $state({ open: false, name: '', busy: false });
  async function makeGroup(e) {
    e.preventDefault();
    making.busy = true;
    try {
      await api('/groups', { method: 'POST', body: { name: making.name.trim(), main: servers.current } });
      await Promise.all([loadSummaries(), reloadServers()]);
      making.open = false;
      await tick();
      window.scrollTo(0, 0);
      card?.add();
    } catch (err) {
      toast(err.message, 'bad');
    } finally {
      making.busy = false;
    }
  }
  let remove = $state({ open: false, busy: false });
  async function doRemove() {
    const id = servers.current;
    remove.busy = true;
    try {
      await api('/servers/' + encodeURIComponent(id), { method: 'DELETE' });
      await reloadServers();
      const next = servers.list.find((s) => s.id !== id);
      if (next) selectServer(next.id);
      toast('Server removed.');
      remove.open = false;
      navigate('/');
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      remove.busy = false;
    }
  }

  async function load() {
    try {
      cfg = await api('/server/config');
      form = structuredClone($state.snapshot(cfg.settings));
      raw = cfg.raw;
      loadError = '';
    } catch (e) {
      loadError = e.message;
    }
  }
  onMount(load);

  const dirtySettings = $derived(cfg && form && JSON.stringify(form) !== JSON.stringify(cfg.settings));
  const dirtyRaw = $derived(cfg && raw !== cfg.raw);

  async function check(source) {
    busy = true;
    saveError = '';
    try {
      const body = source === 'raw' ? { raw } : { settings: form };
      const r = await api('/server/config/check', { method: 'POST', body });
      preview = { ...r, diff: lineDiff(cfg.raw, r.raw), source };
    } catch (e) {
      saveError = e.message;
    } finally {
      busy = false;
    }
  }

  async function save() {
    busy = true;
    saveError = '';
    try {
      const body = preview.source === 'raw' ? { raw: preview.raw, base_version: cfg.version } : { settings: form, base_version: cfg.version };
      cfg = await api('/server/config', { method: 'PUT', body });
      form = structuredClone($state.snapshot(cfg.settings));
      raw = cfg.raw;
      preview = null;
      toast('server.conf saved. Restart OpenVPN to use it.');
    } catch (e) {
      saveError = e.status === 409 ? 'server.conf was changed by someone else. Reload to see the current file.' : e.message;
    } finally {
      busy = false;
    }
  }

  // Restart
  let restart = $state({ open: false, busy: false, result: null });
  async function doRestart() {
    restart.busy = true;
    restart.result = null;
    try {
      restart.result = await api('/server/restart', { method: 'POST', body: { rollback: true } });
      if (restart.result.ok) toast(`OpenVPN restarted in ${Math.round(restart.result.seconds)} s.`);
      await load();
    } catch (e) {
      restart.result = { ok: false, error: e.message };
    } finally {
      restart.busy = false;
    }
  }

  // Backups
  let backups = $state([]);
  let viewing = $state({ open: false, name: '', raw: '' });
  $effect(() => {
    if (tab !== 'backups') return;
    api('/server/backups').then((b) => (backups = b)).catch((e) => toast(e.message, 'bad'));
  });
  async function view(b) {
    try {
      const r = await api(`/server/backups/${b.name}`);
      viewing = { open: true, name: b.name, raw: r.raw };
    } catch (e) {
      toast(e.message, 'bad');
    }
  }
  function useBackup() {
    raw = viewing.raw;
    viewing.open = false;
    tab = 'raw';
    toast('Backup loaded into the editor. Check and save it to restore.');
  }

  // List editing helpers
  let add = $state({ dns: '', split_dns: '' });
  function addTo(key, pattern, msg) {
    const v = add[key].trim();
    if (!v) return;
    if (!pattern.test(v)) {
      toast(msg, 'bad');
      return;
    }
    if (!form[key].includes(v)) form[key] = [...form[key], v];
    add[key] = '';
  }
  const ipRe = /^[0-9a-fA-F:.]+$/;
  const domainRe = /^[A-Za-z0-9]([A-Za-z0-9-]*\.)*[A-Za-z0-9-]+$/;
  const domainMsg = 'Enter a domain like example.com, without * or a leading dot';
  // What is set now, for the folded header.
  const cfgSummary = $derived(
    cfg?.settings
      ? [listenText(cfg.settings.proto, cfg.settings.port), cfg.settings.subnet, cfg.settings.dns?.length ? `DNS ${cfg.settings.dns.join(', ')}` : '']
          .filter(Boolean)
          .join(' · ')
      : '',
  );
  const sockets = $derived(!!cfg?.settings?.sockets?.length);
  const portChanged = $derived(cfg && form && (form.port !== cfg.settings.port || form.proto !== cfg.settings.proto));
</script>

<header class="head">
  <div>
    <h1>Server</h1>
    <p class="muted">OpenVPN's server.conf. Changes are checked by OpenVPN before they are saved.{#if grouped}{' '}They are for every server of the group; port and VPN network are the main server's.{/if}</p>
  </div>
  <button class="btn" onclick={() => (restart = { open: true, busy: false, result: null })}>Restart OpenVPN</button>
</header>

{#if sum?.group}<GroupCard bind:this={card} sv={sum} onchange={loadSummaries} />{/if}

{#if loadError}<div class="banner bad" role="alert">Could not load server.conf: {loadError}</div>{/if}

{#if cfg?.restart_pending}
  <div class="banner warn pending">
    <span>Saved changes are not active yet: OpenVPN is still running with the previous config.</span>
    <button class="btn small primary" onclick={() => (restart = { open: true, busy: false, result: null })}>Apply and restart</button>
  </div>
{/if}

{#if cfg && cfg.problems.length}
  <ul class="problems">
    {#each cfg.problems as p (p.message)}
      <li class:err={p.error}><span class="pill {p.error ? 'bad' : 'warn'}">{p.error ? 'Error' : 'Note'}</span> {p.message}</li>
    {/each}
  </ul>
{/if}

<Fold id="ovpn-config" title="OpenVPN settings" summary={cfgSummary}>
  {#snippet badge()}{#if cfg?.restart_pending}<span class="pill warn">restart pending</span>{/if}{/snippet}
  <div class="cfg">
<div class="tabs" role="tablist">
  {#each [['settings', 'Settings'], ['raw', 'server.conf'], ['backups', 'Backups']].filter(([key]) => key === 'settings' || !readOnly()) as [key, label] (key)}
    <button role="tab" aria-selected={tab === key} onclick={() => (tab = key)}>{label}</button>
  {/each}
</div>

{#if form && tab === 'settings'}
  <form class="panel settings" onsubmit={(e) => { e.preventDefault(); check('settings'); }}>
    <section>
      <h2>Connection</h2>
      <div class="grid">
        <label class="field"><span>Port</span><input type="number" min="1" max="65535" bind:value={form.port} disabled={sockets} /></label>
        <label class="field">
          <span>Protocol</span>
          <select bind:value={form.proto} disabled={sockets}>
            <option value="udp">UDP (recommended)</option>
            <option value="tcp">TCP</option>
            {#if cfg.udp_tcp_supported || form.proto === 'udp+tcp'}<option value="udp+tcp">UDP + TCP (TCP where UDP is blocked)</option>{/if}
            <option value="udp6">UDP over IPv6</option>
            <option value="tcp6">TCP over IPv6</option>
          </select>
          {#if form.proto === 'udp+tcp'}<span class="hint">One server on both: profiles try UDP first and switch to TCP after 10 seconds, e.g. on hotel or guest Wi-Fi.</span>{/if}
        </label>
        <label class="field"><span>Max clients</span><input type="number" min="0" bind:value={form.max_clients} /><span class="hint">0 = no limit</span></label>
      </div>
      {#if sockets}
        <p class="hint">Listening is set in server.conf by hand: <code>{cfg.settings.sockets.join(' · ')}</code>. Port and protocol are kept as they are; change them on the server.conf tab.</p>
      {:else if portChanged && (form.proto === 'udp+tcp' || cfg.settings.proto === 'udp+tcp') && form.port === cfg.settings.port}
        <p class="banner warn">{#if form.proto === 'udp+tcp'}Profiles downloaded from now on try UDP, then TCP: send them to the devices again. In Docker, publish the port for TCP as well (first server: <code>"$&#123;VPN_PORT:-1194&#125;:1194/tcp"</code> in docker-compose.yml).{:else}Profiles downloaded from now on use {listenText(form.proto)} only. Devices with a UDP + TCP profile still connect over UDP, but no longer fall back to TCP.{/if}</p>
      {:else if portChanged}
        <p class="banner warn">Client profiles contain the port and protocol: update the <code>remote</code> line in <strong>Client profile template</strong> below, the port mapping, and send new profiles to every device.</p>
      {/if}
    </section>

    <section>
      <h2>VPN network</h2>
      <div class="grid">
        <label class="field"><span>Subnet</span><input bind:value={form.subnet} placeholder="10.8.0.0/24" /><span class="hint">Changing it moves every client to new addresses.</span></label>
        <label class="field">
          <span>Topology</span>
          <select bind:value={form.topology}>
            <option value="subnet">subnet (recommended)</option>
            <option value="net30">net30 (old default)</option>
            <option value="p2p">p2p</option>
          </select>
        </label>
      </div>
      <label class="check"><input type="checkbox" bind:checked={form.duplicate_cn} /> Allow one certificate on several devices at the same time</label>
    </section>

    <section>
      <h2>DNS for clients</h2>
      <div class="chips">
        {#each form.dns as d (d)}<span class="chip mono">{d}<button type="button" aria-label="Remove {d}" onclick={() => (form.dns = form.dns.filter((x) => x !== d))}>×</button></span>{/each}
      </div>
      <div class="add">
        <input bind:value={add.dns} placeholder="1.1.1.1" aria-label="Add a DNS server" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addTo('dns', ipRe, 'Enter an IP address'))} />
        <button type="button" class="btn small" onclick={() => addTo('dns', ipRe, 'Enter an IP address')}>Add</button>
      </div>
      <label class="field narrow"><span>Search domain</span><input bind:value={form.domain} placeholder="home.lan" /></label>
      {#if cfg.settings.dns_lines?.length}
        <p class="hint">DNS options are set in server.conf by hand: <code>{cfg.settings.dns_lines.join(' · ')}</code>. Clients with OpenVPN 2.6 or newer use these lines instead of the DNS servers and search domain above. They are kept as they are; change them on the server.conf tab.</p>
      {:else}
        <div class="split">
          <span class="label">Split DNS domains (optional)</span>
          {#if form.split_dns?.length}
            <div class="chips">
              {#each form.split_dns as d (d)}<span class="chip mono">{d}<button type="button" aria-label="Remove {d}" onclick={() => (form.split_dns = form.split_dns.filter((x) => x !== d))}>×</button></span>{/each}
            </div>
          {/if}
          <div class="add">
            <input bind:value={add.split_dns} placeholder="example.com" aria-label="Add a split DNS domain" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addTo('split_dns', domainRe, domainMsg))} />
            <button type="button" class="btn small" onclick={() => addTo('split_dns', domainRe, domainMsg)}>Add</button>
          </div>
          <p class="hint">Only these domains and their subdomains use the DNS servers above; everything else uses the device's own DNS. Needs OpenVPN 2.6 or newer on the device (on Windows with the DCO driver).</p>
        </div>
      {/if}
    </section>

    <section>
      <h2>Routing</h2>
      <p class="hint">Routes, all traffic through the VPN and client-to-client are on the <a href="/network">Network</a> page, next to the map of who reaches what.</p>
    </section>

    {#if saveError}<div class="banner bad" role="alert">{saveError}</div>{/if}
    <div class="actions">
      <button type="button" class="btn" disabled={!dirtySettings || busy} onclick={() => (form = structuredClone($state.snapshot(cfg.settings)))}>Discard</button>
      <button type="submit" class="btn primary" disabled={!dirtySettings || busy}>{busy ? 'Checking…' : 'Review changes'}</button>
    </div>
  </form>
{/if}

{#if cfg && tab === 'raw'}
  <div class="panel rawbox">
    <textarea bind:value={raw} spellcheck="false" aria-label="server.conf" rows="28"></textarea>
    {#if saveError}<div class="banner bad" role="alert">{saveError}</div>{/if}
    <div class="actions">
      <button class="btn" disabled={!dirtyRaw || busy} onclick={() => (raw = cfg.raw)}>Discard</button>
      <button class="btn primary" disabled={!dirtyRaw || busy} onclick={() => check('raw')}>{busy ? 'Checking…' : 'Review changes'}</button>
    </div>
  </div>
{/if}

{#if tab === 'backups'}
  <section class="panel">
    {#if backups.length === 0}
      <p class="empty">No backups yet. Every save keeps the previous file (the last 10).</p>
    {:else}
      <table>
        <thead><tr><th>Saved over</th><th class="num">Size</th><th></th></tr></thead>
        <tbody>
          {#each backups as b (b.name)}
            <tr>
              <td>{dateTime(b.time)} <span class="mono faint small">{b.name}</span></td>
              <td class="num">{b.size} B</td>
              <td class="act"><button class="btn small keep" onclick={() => view(b)}>View</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>
{/if}
  </div>
</Fold>

{#if !readOnly()}<ClientTemplate />{/if}

<PKISettings />

{#if grouped}<p class="muted small only-main">Scripts and backup: the main server only, on node {nodeOf(currentServer()).name}.</p>{/if}
<ServerScripts />

<ServerBackup />

{#if currentServer() && !currentServer().group && currentServer().pki_ready}
  <Fold id="group" title="Server group" summary="the same clients on a second server">
    <div class="panel-body remove-row">
      <p class="muted">Puts a second OpenVPN server on another node, with the same clients. Each client gets one profile with both addresses: when one server is down, it connects to the other. Clients, settings and access rules are then changed in one place.</p>
      <button class="btn" onclick={() => (making = { open: true, name: currentServer().name, busy: false })}>Make a group</button>
    </div>
  </Fold>
{/if}

{#if removable}
  <Fold id="remove" title="Remove server" summary="stops this OpenVPN server; its certificates are kept">
    <div class="panel-body remove-row">
      <p class="muted">Stops this OpenVPN server. Its clients can no longer connect. Its certificates and settings are kept in a folder named <code>.removed</code> next to it; traffic history stays.</p>
      <button class="btn danger" onclick={() => (remove = { open: true, busy: false })}>Remove server</button>
    </div>
  </Fold>
{/if}

<Dialog bind:open={making.open} title="Make a server group">
  <form id="make-group" onsubmit={makeGroup}>
    <label class="field"><span>Name of the group</span><input bind:value={making.name} maxlength="60" required /><span class="hint">Shown instead of this server's name. Nothing changes for the clients until you add a server.</span></label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (making.open = false)}>Cancel</button>
    <button class="btn primary" type="submit" form="make-group" disabled={making.busy || !making.name.trim()}>{making.busy ? 'One moment…' : 'Next: add a server'}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={remove.open} title="Remove this server?">
  <p><strong>OpenVPN {currentServer()?.name}</strong> ({currentServer()?.id}) on <strong>{where(currentServer())}</strong> stops, and devices using it can no longer connect.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (remove.open = false)}>Cancel</button>
    <button class="btn danger solid" disabled={remove.busy} onclick={doRemove}>{remove.busy ? 'Removing…' : 'Remove server'}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={() => preview !== null, (v) => !v && (preview = null)} title="Review changes to server.conf">
  {#if preview}
    {#if preview.problems.length}
      <ul class="problems in-dialog">
        {#each preview.problems as p (p.message)}
          <li><span class="pill {p.error ? 'bad' : 'warn'}">{p.error ? 'Error' : 'Note'}</span> {p.message}</li>
        {/each}
      </ul>
    {/if}
    {#if preview.diff.length === 0}
      <p class="muted">No changes.</p>
    {:else}
      <pre class="diff">{#each preview.diff as l, i (i)}<span class="d{l.op === '+' ? 'add' : l.op === '-' ? 'del' : l.op === '…' ? 'gap' : 'eq'}">{l.op === '…' ? '  …' : l.op + ' ' + l.text}</span>
{/each}</pre>
    {/if}
    {#if saveError}<div class="banner bad" role="alert">{saveError}</div>{/if}
    <p class="hint">Saving does not restart OpenVPN; clients stay connected until you apply.</p>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (preview = null)}>Back</button>
    <button class="btn primary" disabled={busy || !preview || preview.diff.length === 0 || preview.problems.some((p) => p.error)} onclick={save}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={restart.open} title="Restart OpenVPN?">
  {#if restart.result}
    {#if restart.result.ok}
      <p class="banner ok-banner">OpenVPN is running again ({restart.result.openvpn_version?.split(' ').slice(0, 2).join(' ')}). Clients reconnect on their own.</p>
    {:else}
      <p class="banner bad">{restart.result.error}</p>
    {/if}
  {:else}
    <p>Every client {grouped ? 'of the main server ' : ''}is disconnected and reconnects within a few seconds.{#if grouped}{' '}The other servers of the group restart after it, one at a time, if they have new settings.{/if}</p>
    <p class="muted small">If OpenVPN does not come back within 30 seconds, the config it ran with before is restored and it is started again.</p>
    {#if cfg?.restart_method === 'SIGHUP'}
      <p class="hint">Restart uses SIGHUP (OpenVPN re-reads its config). If it drops privileges (user nobody), some changes need a full service restart.</p>
    {/if}
  {/if}
  {#snippet actions()}
    {#if restart.result}
      <button class="btn" onclick={() => (restart.open = false)}>Close</button>
    {:else}
      <button class="btn" onclick={() => (restart.open = false)}>Cancel</button>
      <button class="btn primary" disabled={restart.busy} onclick={doRestart}>{restart.busy ? 'Restarting…' : 'Restart'}</button>
    {/if}
  {/snippet}
</Dialog>

<Dialog bind:open={viewing.open} title="Backup {viewing.name}">
  <pre class="diff">{viewing.raw}</pre>
  {#snippet actions()}
    <button class="btn" onclick={() => (viewing.open = false)}>Close</button>
    <button class="btn primary" onclick={useBackup}>Load into editor</button>
  {/snippet}
</Dialog>

<style>
  .only-main { margin: 0 0 var(--space-2); }
  .remove-row { display: flex; gap: var(--space-4); align-items: center; justify-content: space-between; }
  @media (max-width: 600px) { .remove-row { flex-direction: column; align-items: stretch; } }
  .head { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-4); margin-bottom: var(--space-5); }
  .head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-3); }
  .pending { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  .problems { list-style: none; margin: 0 0 var(--space-4); padding: 0; display: grid; gap: 6px; font-size: var(--step--1); }
  .problems li { display: flex; gap: var(--space-2); align-items: baseline; }
  .problems.in-dialog { margin: 0; }

  .cfg { padding: var(--space-4) var(--space-5) var(--space-5); }
  .tabs { display: flex; gap: 2px; margin-bottom: var(--space-3); }
  .tabs button { height: 32px; padding: 0 var(--space-3); border: 0; border-radius: var(--radius-s); background: transparent; color: var(--ink-2); font: inherit; font-weight: 500; cursor: pointer; }
  .tabs button:hover { background: var(--sunken); color: var(--ink); }
  .tabs button[aria-selected='true'] { background: var(--surface); color: var(--ink); box-shadow: inset 0 0 0 1px var(--line); }

  .settings { display: grid; }
  .settings section { display: grid; gap: var(--space-3); padding: var(--space-5); border-bottom: 1px solid var(--line); }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: var(--space-3); }
  .narrow { max-width: 280px; }
  .split { display: grid; gap: var(--space-2); }
  .split .label { font-size: var(--step--1); font-weight: 500; color: var(--ink-2); }
  .check { display: flex; gap: var(--space-2); align-items: center; }
  .check input { height: auto; }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; }
  .chips:empty { display: none; }
  .chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 4px 2px 8px; border-radius: var(--radius-s); background: var(--sunken); font-size: 13px; }
  .chip button { width: 20px; height: 20px; border: 0; border-radius: 3px; background: none; color: var(--ink-2); font-size: 15px; line-height: 1; cursor: pointer; }
  .chip button:hover { background: var(--line); color: var(--ink); }
  .add { display: flex; gap: var(--space-2); max-width: 420px; }
  .add input { flex: 1; }
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); padding: var(--space-4) var(--space-5); }
  .settings .banner { margin: 0; }

  .rawbox { display: grid; }
  textarea {
    width: 100%;
    min-height: 420px;
    padding: var(--space-4);
    border: 0;
    border-bottom: 1px solid var(--line);
    border-radius: var(--radius-m) var(--radius-m) 0 0;
    background: var(--surface);
    color: var(--ink);
    font-family: var(--mono);
    font-size: 13px;
    line-height: 1.55;
    resize: vertical;
  }
  .rawbox .banner { margin: var(--space-3) var(--space-5) 0; }

  .diff {
    margin: 0;
    max-height: 50vh;
    overflow: auto;
    padding: var(--space-3);
    border-radius: var(--radius-s);
    background: var(--sunken);
    font-family: var(--mono);
    font-size: 12.5px;
    line-height: 1.5;
    white-space: pre-wrap;
    word-break: break-all;
  }
  .dadd { color: var(--ok); background: var(--ok-soft); display: inline-block; width: 100%; }
  .ddel { color: var(--bad); background: var(--bad-soft); display: inline-block; width: 100%; text-decoration: line-through; text-decoration-color: color-mix(in srgb, var(--bad) 40%, transparent); }
  .deq { color: var(--ink-3); }
  .dgap { color: var(--ink-3); }
  .ok-banner { background: var(--ok-soft); color: var(--ok); }
  td.act { text-align: right; }
  code { font-family: var(--mono); font-size: 12px; }
</style>

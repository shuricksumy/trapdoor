<script>
  import { onMount } from 'svelte';
  import { api, poll } from '../lib/api.js';
  import { money } from '../lib/limits.js';
  import { bytes, duration, relative, certState, date } from '../lib/format.js';
  import { currentServer, settings, toast, servers, emergencyFor } from '../lib/state.svelte.js';
  import Dialog from '../lib/Dialog.svelte';
  import ConnectionsMap from '../lib/ConnectionsMap.svelte';
  import TodayTrace from '../lib/TodayTrace.svelte';
  import { clientPage, downText } from '../lib/client.js';
  import { setClientNames, clientName, clientTitle } from '../lib/names.svelte.js';
  import { crlAttention } from '../lib/crl.js';
  import { refusedWhy, blockedTries, stuck, triedText } from '../lib/emergency.js';
  import { looping, loopHint, times } from '../lib/attempts.js';

  let status = $state(null);

  const srv = $derived(status?.agent?.servers?.find((x) => x.id === servers.current));
  let live = $state(null);
  let liveError = $state('');
  let history = $state([]);
  let today = $state(null);
  let cost = $state(null); // this month's traffic cost (prices on the Limits page)
  let certs = $state([]);
  let loops = $state([]); // clients that connect again and again (last 24 hours)
  let refusedList = $state([]);
  let triedList = $state([]); // blocked, but the device tries to connect
  let downList = $state([]); // always-on clients that are offline
  // Devices that are back but cannot connect, without the one emergency access is on for.
  const tried = $derived(triedList.filter((r) => !emergencyFor(r.name)));
  const refused = $derived(refusedList.filter((r) => !emergencyFor(r.name)));
  const down = $derived(downList.filter((d) => !emergencyFor(d.name) && !refused.some((r) => r.name === d.name)));
  let now = $state(new Date());

  async function refresh() {
    now = new Date();
    const [st, hs, rep, cs] = await Promise.allSettled([
      api('/status'),
      api('/history/sessions?preset=today&limit=500'),
      api('/stats?preset=today'),
      api('/certs'),
    ]);
    if (st.status === 'fulfilled') status = st.value;
    if (hs.status === 'fulfilled') history = hs.value;
    if (rep.status === 'fulfilled') today = rep.value;
    api('/attempts?days=1').then((a) => { loops = a.loops; refusedList = stuck(a.refused); triedList = blockedTries(a.refused); }, () => {});
    api('/down').then((d) => (downList = d), () => {});
    api('/cost').then((c) => (cost = c), () => {});
    if (cs.status === 'fulfilled') {
      certs = cs.value;
      setClientNames(certs);
    }
    try {
      live = await api('/sessions');
      liveError = '';
    } catch (e) {
      liveError = e.message;
    }
  }
  onMount(() => poll(refresh, 15000));

  const attention = $derived(
    certs
      .filter((c) => c.current && c.status !== 'revoked')
      .map((c) => ({ c, st: certState(c, c.kind === 'server' ? 90 : settings.expiryWarnDays) }))
      .filter(({ st }) => st.key === 'expiring' || st.key === 'expired')
      .sort((a, b) => new Date(a.c.not_after) - new Date(b.c.not_after)),
  );
  const crls = $derived(crlAttention(srv?.crls));
  const caDays = $derived(srv?.ca_not_after ? (new Date(srv?.ca_not_after) - Date.now()) / 86400000 : Infinity);

  let renewServer = $state({ open: false, name: '', busy: false });
  async function doRenewServer() {
    renewServer.busy = true;
    try {
      await api(`/certs/${renewServer.name}/renew`, { method: 'POST' });
      toast('Server certificate renewed. Restart OpenVPN to use it.');
      renewServer.open = false;
      await refresh();
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      renewServer.busy = false;
    }
  }

  const serverProblem = $derived(
    !status ? '' : !status.agent_ok ? 'The agent is not reachable, so nothing can be changed right now.' : srv?.mgmt_error ? 'OpenVPN does not answer on its management interface. Live sessions and kicking are unavailable.' : '',
  );
</script>

<header class="page-head">
  <div>
    <h1>Overview</h1>
    {#if status?.agent_ok}
      <p class="muted">
        {status.agent.hostname}
        {#if srv?.openvpn_version}running {srv?.openvpn_version.split(' ').slice(0, 2).join(' ')}{/if}
      </p>
    {/if}
  </div>
</header>

{#if settings.setupNeeded}
  <div class="banner warn setup" role="status"><span>OpenVPN is not set up yet.</span> <a class="btn small primary" href="/setup">Set up the server</a></div>
{:else if serverProblem}<div class="banner bad" role="alert">{serverProblem}</div>{/if}

<section class="summary" class:five={cost?.priced} aria-label="Today">
  <div>
    <span class="k">Connected now</span>
    <span class="v">{live ? live.sessions.length : '–'}</span>
  </div>
  <div>
    <span class="k">Downloaded today</span>
    <span class="v">{today ? bytes(today.total.download) : '–'}</span>
  </div>
  <div>
    <span class="k">Uploaded today</span>
    <span class="v">{today ? bytes(today.total.upload) : '–'}</span>
  </div>
  <div>
    <span class="k">Sessions today</span>
    <span class="v">{today ? today.total.sessions : '–'}</span>
  </div>
  {#if cost?.priced}
    <a class="costtile" href="/limits" title="Prices and traffic alarms on the Limits page">
      <span class="k">Cost this month</span>
      <span class="v">{money(cost.cost, cost.currency)}</span>
      {#if cost.projected}<span class="faint small">≈ {money(cost.projected, cost.currency)} by the month's end</span>{/if}
    </a>
  {/if}
</section>

{#if currentServer() && !settings.setupNeeded}<ConnectionsMap server={currentServer()} />{/if}

<section class="panel">
  <div class="panel-head">
    <h2>Today</h2>
    <a class="small" href="/statistics?preset=today">Traffic details</a>
  </div>
  <div class="panel-body">
    <TodayTrace sessions={history} {now} label={clientName} />
  </div>
</section>

<div class="cols">
  <section class="panel">
    <div class="panel-head">
      <h2>Connected now</h2>
      <a class="small" href="/sessions">All sessions</a>
    </div>
    {#if liveError}
      <p class="empty">Live sessions are unavailable: {liveError}</p>
    {:else if live && live.sessions.length === 0}
      <p class="empty">No one is connected.</p>
    {:else if live}
      <ul class="list">
        {#each live.sessions as s (s.client_id)}
          <li>
            <a class="pill {s.emergency ? 'bad' : 'ok'}" href={clientPage(s.name)} title={s.emergency ? 'Connected through emergency access' : clientTitle(s.name)}>{clientName(s.name)}{s.emergency ? ' · emergency' : ''}</a>
            <span class="mono faint">{s.virtual_address}</span>
            <span class="muted small right">{duration((now - new Date(s.connected_since)) / 1000)}, {bytes(s.bytes_sent + s.bytes_received)}</span>
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  <section class="panel">
    <div class="panel-head">
      <h2>Needs attention</h2>
      <a class="small" href="/clients?show=expiring">Clients</a>
    </div>
    {#if attention.length === 0 && caDays >= 90 && crls.length === 0 && loops.length === 0 && refused.length === 0 && tried.length === 0 && down.length === 0}
      <p class="empty">No certificates expire in the next {settings.expiryWarnDays} days.</p>
    {:else}
      <ul class="list">
        {#if caDays < 90}
          <li>
            <span class="pill bad">CA: {srv?.ca_name}</span>
            <span class="muted small right">Expires {relative(srv?.ca_not_after)} ({date(srv?.ca_not_after)}). Every client stops working then.</span>
          </li>
        {/if}
        {#each crls as c, i (i)}
          <li>
            <span class="pill bad" title="{c.path}: {c.error ? 'fix or replace the file' : c.own ? 'trapdoor renews it on its own, so see the agent\'s log' : 'renew it where it comes from'}">CRL: {c.issuer || c.path}</span>
            {#if c.error}
              <span class="muted small right">{c.path} cannot be read.</span>
            {:else if new Date(c.next_update) < new Date()}
              <span class="muted small right">Expired {relative(c.next_update)}. Every client is rejected.</span>
            {:else}
              <span class="muted small right">Expires {relative(c.next_update)} ({date(c.next_update)}). Every client stops working then.</span>
            {/if}
          </li>
        {/each}
        {#each tried as r (r.name)}
          <li>
            <a class="pill bad" href={clientPage(r.name)} title={clientTitle(r.name)}>{clientName(r.name)}</a>
            <span class="muted small right">Blocked, and it tried to connect {triedText(r, now)}.</span>
          </li>
        {/each}
        {#each refused as r (r.name)}
          <li>
            <a class="pill bad" href={clientPage(r.name)} title={clientTitle(r.name)}>{clientName(r.name)}</a>
            <span class="muted small right">Back, but cannot connect: {refusedWhy(r)}. <a href={clientPage(r.name)}>Help it</a></span>
          </li>
        {/each}
        {#each down as d (d.name)}
          <li>
            <a class="pill bad" href={clientPage(d.name)} title={clientTitle(d.name)}>{clientName(d.name)}</a>
            <span class="muted small right">It {downText(d, now)}.</span>
          </li>
        {/each}
        {#each loops as l (l.name)}
          <li>
            <a class="pill warn" href={clientPage(l.name)} title={clientTitle(l.name)}>{clientName(l.name)}</a>
            <span class="muted small right" title={loopHint(l)}>{looping(l) ? 'Keeps reconnecting' : 'Kept reconnecting'}: {times(l.count)} in the last 24 hours. <a href="/sessions">Why?</a></span>
          </li>
        {/each}
        {#each attention as { c, st } (c.serial)}
          <li>
            {#if c.kind === 'server'}<span class="pill {st.tone}">{clientName(c.name)}</span>{:else}<a class="pill {st.tone}" href={clientPage(c.name)} title={clientTitle(c.name)}>{clientName(c.name)}</a>{/if}
            {#if c.kind === 'server'}<span class="faint small">server certificate</span>{/if}
            <span class="muted small right">{st.key === 'expired' ? 'Expired' : 'Expires'} {relative(c.not_after)}</span>
            {#if c.kind === 'server'}
              <button class="btn small" onclick={() => (renewServer = { open: true, name: c.name, busy: false })}>Renew</button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </section>
</div>

<Dialog bind:open={renewServer.open} title="Renew the server certificate?">
  <p>A new certificate for <strong>{renewServer.name}</strong> is issued with the same key. Clients are not affected.</p>
  <p class="muted">OpenVPN keeps using the old certificate until it is restarted, so restart it afterwards (for Docker: <code>docker compose restart openvpn</code>). If server.conf points to a copy of the certificate, update the copy first.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (renewServer.open = false)}>Cancel</button>
    <button class="btn primary" disabled={renewServer.busy} onclick={doRenewServer}>{renewServer.busy ? 'Renewing…' : 'Renew'}</button>
  {/snippet}
</Dialog>

<style>
  .setup { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  .page-head { margin-bottom: var(--space-5); }
  .page-head p { margin-top: var(--space-1); }
  .banner { margin-bottom: var(--space-4); }

  .summary {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    margin-bottom: var(--space-5);
    border-top: 1px solid var(--line);
    border-bottom: 1px solid var(--line);
  }
  .summary > div {
    display: grid;
    gap: 2px;
    padding: var(--space-4) var(--space-4) var(--space-4) 0;
  }
  .summary > div + div { padding-left: var(--space-4); border-left: 1px solid var(--line); }
  .summary.five { grid-template-columns: repeat(5, 1fr); }
  .summary > .costtile { display: grid; gap: 2px; padding: var(--space-4) 0 var(--space-4) var(--space-4); border-left: 1px solid var(--line); color: inherit; text-decoration: none; }
  .summary > .costtile:hover .v { color: var(--accent); }
  .small { font-size: var(--step--1); }
  .k { font-size: var(--step--1); color: var(--ink-2); }
  .v { font-size: var(--step-2); font-weight: 500; letter-spacing: -0.01em; }

  .panel { margin-bottom: var(--space-5); }
  .cols { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-5); }
  .cols .panel { margin-bottom: 0; }

  .list { list-style: none; margin: 0; padding: var(--space-3) var(--space-5) var(--space-4); }
  .list li {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: 8px 0;
    border-bottom: 1px solid var(--line);
  }
  .list li:last-child { border-bottom: 0; }
  .right { margin-left: auto; text-align: right; }

  @media (max-width: 900px) {
    .cols { grid-template-columns: 1fr; }
  }
  @media (max-width: 760px) {
    .summary, .summary.five { grid-template-columns: 1fr 1fr; }
    .summary > .costtile { grid-column: 1 / -1; padding-left: 0; border-left: 0; border-top: 1px solid var(--line); }
    .summary > div:nth-child(3) { padding-left: 0; border-left: 0; }
    .summary > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
  }
</style>

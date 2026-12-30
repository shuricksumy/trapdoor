<script>
  // One client of the selected server: is it online, its traffic and uptime,
  // its profile, network, limits, addresses and refused attempts, and every
  // action. The same page for OpenVPN, WireGuard and AmneziaWG.
  import { onMount } from 'svelte';
  import { api, apiURL, poll } from '../lib/api.js';
  import { bytes, date, dateTime, duration, relative } from '../lib/format.js';
  import { currentServer, emergencyFor, navigate, readOnly, route, servers, settings } from '../lib/state.svelte.js';
  import { clientName, setClientNames } from '../lib/names.svelte.js';
  import { clientDays, clientPage, clientPills, historyClock, ipOf, loginText, networkOf } from '../lib/client.js';
  import { certAction, loadOwners, setInfo, setNotify } from '../lib/clientActions.js';
  import { money, overText, quotaText, resetsIn, speedPair, usagePct } from '../lib/limits.js';
  import { kind as attemptKind, times } from '../lib/attempts.js';
  import { refusedWhy, triedText, timeLeft } from '../lib/emergency.js';
  import { placeMenu } from '../lib/menu.js';
  import BarChart from '../lib/BarChart.svelte';
  import CertConfirm from '../lib/CertConfirm.svelte';
  import CheckClient from '../lib/CheckClient.svelte';
  import DisplayName from '../lib/DisplayName.svelte';
  import EmergencyDialog from '../lib/EmergencyDialog.svelte';
  import LimitsDialog from '../lib/LimitsDialog.svelte';
  import LinuxSetup from '../lib/LinuxSetup.svelte';
  import NetworkDialog from '../lib/NetworkDialog.svelte';
  import NoteDialog from '../lib/NoteDialog.svelte';
  import OwnerIcon from '../lib/OwnerIcon.svelte';
  import GiveDialog from '../lib/GiveDialog.svelte';
  import { devicePage, ownerPage } from '../lib/owners.js';
  import PeerConfig from '../lib/PeerConfig.svelte';
  import PeerConfirm from '../lib/PeerConfirm.svelte';
  import PeerForm from '../lib/PeerForm.svelte';
  import PlacesPanel from '../lib/PlacesPanel.svelte';
  import SendProfile from '../lib/SendProfile.svelte';
  import TwoFactor from '../lib/TwoFactor.svelte';

  // App.svelte makes a new page for another client or server.
  const name = route.query.get('name') ?? '';
  const at = encodeURIComponent(name);
  const type = currentServer()?.type ?? 'openvpn';
  const vpn = type === 'openvpn';

  let now = $state(new Date());
  let loaded = $state(false);
  let error = $state('');
  let certs = $state([]); // OpenVPN: this client's certificates, the current one first
  let peers = $state([]); // WireGuard: every client (the form suggests free addresses)
  let live = $state([]); // its open sessions
  let record = $state(null);
  let uptime = $state(null);
  let sessions = $state([]);
  let month = $state(null);
  let network = $state(null);
  let srvNet = $state(null); // OpenVPN: the server's own network settings
  let named = $state([]); // its named networks
  let info = $state({ note: '', always_on: false });
  let owner = $state(null); // the person or place it belongs to
  let auth = $state(null);
  let defaults = $state(null); // WireGuard: the server's client defaults
  let limits = $state(null);
  let email = $state('');
  let notify = $state(false);
  let refused = $state(null);

  const cert = $derived(certs.find((c) => c.current));
  const older = $derived(certs.filter((c) => !c.current));
  const peer = $derived(peers.find((p) => p.name === name));
  const exists = $derived(!!cert || !!peer);
  const label = $derived(cert?.notes || peer?.notes || name);
  const online = $derived(live.length > 0);
  const em = $derived(emergencyFor(name));
  const pills = $derived(clientPills({ cert, peer, online, alwaysOn: info.always_on, warnDays: settings.expiryWarnDays }));
  const usable = $derived(cert ? cert.status === 'valid' : !!peer && !peer.disabled);
  const row = $derived(limits?.clients?.find((c) => c.name === name));
  const pct = $derived(row ? usagePct(row.used, row.limit.quota_mb) : null);
  const days = $derived(uptime ? clientDays(uptime, name, now, record?.first_seen) : null);
  const nets = $derived(peer || network ? networkOf(name, { net: network, server: srvNet, named, peer, peers, defaults }) : null);
  const recent = $derived(sessions.slice(0, 8));
  const address = $derived(peer?.address || live.find((s) => s.virtual_address)?.virtual_address || network?.static_ip || '');
  // Seen by the live list before the recorded history has it.
  const lastSeen = $derived(record?.last_seen);

  // Every few seconds: what changes by itself.
  async function refresh() {
    now = new Date();
    try {
      const list = await api(vpn ? '/certs' : '/peers');
      setClientNames(list);
      if (vpn) certs = list.filter((c) => c.name === name && c.kind !== 'server').sort((a, b) => b.current - a.current);
      else peers = list;
      error = '';
    } catch (e) {
      error = e.message;
    } finally {
      loaded = true;
    }
    api('/sessions').then((l) => {
      live = l.sessions.filter((s) => s.name === name);
      if (historyDue(live.map((s) => s.connected_since).join())) history();
    }, () => (live = []));
    if (vpn) api('/attempts?days=1').then((a) => (refused = (a.refused ?? []).find((r) => r.name === name) ?? null), () => {});
  }
  // Each part shows when it arrives; one that cannot be read is left out.
  const get = (path, set) => api(path).then(set, () => {});
  // What is recorded: every minute, and when the client connects or disconnects.
  const historyDue = historyClock();
  let recorded = $state(0); // counts up: load the traffic chart again
  function history() {
    recorded++;
    get(`/history/client/${at}`, (r) => (record = r));
    get('/history/uptime?range=30d', (r) => (uptime = r));
    get(`/history/sessions?preset=last_30_days&limit=50&name=${at}`, (r) => (sessions = r));
    get(`/stats?preset=this_month&name=${at}`, (r) => (month = r.total));
  }
  const loadOwner = () => loadOwners().then((m) => (owner = m[name] ?? null), () => {});
  // Once, and after a change here: the settings too.
  function details() {
    history();
    get('/limits', (r) => (limits = r));
    loadOwner();
    get('/emails', (r) => (email = r[name] ?? ''));
    get('/notify', (r) => (notify = !!r[name]));
    get('/client-info', (r) => (info = r[name] ?? { note: '', always_on: false }));
    if (vpn) {
      get(`/certs/${at}/network`, (r) => (network = r));
      get('/network', (r) => (srvNet = r));
      get('/named-networks', (r) => (named = r.networks));
      get(`/certs/${at}/auth`, (r) => (auth = r));
    } else get('/settings', (r) => (defaults = r));
  }
  async function reload() {
    await refresh();
    details();
  }
  onMount(() => {
    details();
    return poll(refresh, 10000);
  });

  // Traffic chart
  const periods = [
    { key: 'last_30_days', label: '30 days', group: 'day' },
    { key: 'this_month', label: 'This month', group: 'day' },
    { key: 'last_month', label: 'Last month', group: 'day' },
    { key: 'this_year', label: 'This year', group: 'month' },
  ];
  let period = $state(periods[0]);
  let traffic = $state(null);
  $effect(() => {
    void recorded;
    const ctl = new AbortController();
    api(`/stats?preset=${period.key}&group=${period.group}&name=${at}`, { signal: ctl.signal }).then((r) => (traffic = r), () => {});
    return () => ctl.abort();
  });

  const dayText = (d) => {
    const when = new Date(d.start).toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' });
    return `${when}: ${d.seconds ? `online ${duration(d.seconds)}` : 'not connected'}`;
  };

  // Recent times: no year.
  const moment = (t) => new Date(t).toLocaleString([], { day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' });

  // Dialogs
  let checking = $state(false);
  let twoFactor = $state(false);
  let linux = $state(false);
  let netOpen = $state(false);
  let noting = $state(false);
  let giving = $state();
  const chooseOwner = () => giving.give([{ server: servers.current, name, label }], null, owner && (owner.device ? { type: 'device', id: owner.device.id } : { type: 'owner', id: owner.id }));
  let limiting = $state(false);
  let mailing = $state(false);
  let naming = $state(false);
  let confirm = $state({ open: false, kind: '' });
  let removing = $state(false);
  let emergency = $state({ open: false, client: null });
  let peerForm = $state();
  let peerConfig = $state();
  let menu = $state();

  const pick = (fn) => () => {
    menu.open = false;
    fn();
  };
  const ask = (kind) => (confirm = { open: true, kind });
  const openEmergency = () => (emergency = { open: true, client: { name, label: cert?.notes || '', revoked: cert?.status === 'revoked', ip: refused?.ip ?? '' } });
  async function act(kind) {
    if (await certAction(kind, name)) reload();
  }
  let saving = $state(false);
  async function toggleNotify() {
    saving = true;
    if (await setNotify(name, !notify)) notify = !notify;
    saving = false;
  }
  async function toggleAlways() {
    saving = true;
    const r = await setInfo(name, { always_on: !info.always_on }, info.always_on ? 'No longer marked always on.' : 'Marked always on: Home and Overview say when it is offline.');
    if (r) info = r;
    saving = false;
  }
</script>

{#snippet item(k, v, mono = false)}
  <div><dt>{k}</dt><dd class:mono>{v}</dd></div>
{/snippet}

{#snippet toggle(id, text, on, change, hint)}
  <div>
    <dt {id} title={hint}>{text}</dt>
    <dd><button class={{ switch: true, on }} role="switch" aria-checked={on} aria-labelledby={id} disabled={saving || readOnly()} title={readOnly() ? hint : `${hint} Click to turn it ${on ? 'off' : 'on'}.`} onclick={change}><i></i>{on ? 'On' : 'Off'}</button></dd>
  </div>
{/snippet}

{#snippet switches()}
  {@render toggle('messages', 'Online / offline messages', notify, toggleNotify, 'A message each time it goes online or offline.')}
  {@render toggle('always', 'Always on', info.always_on, toggleAlways, 'It should always be online, like a router: Home and Overview say when it is not.')}
{/snippet}

{#snippet linuxRow()}
  {#if usable && !readOnly()}<div><dt>Linux machine</dt><dd><button class="link" onclick={() => (linux = true)}>Set up, step by step</button></dd></div>{/if}
{/snippet}

{#snippet netlist(title, list, none)}
  <div class="nets">
    <h3>{title}</h3>
    {#if list.length}
      <ul>
        {#each list as n, i (i)}
          <li>
            <span>{#if n.name}{n.name}{:else}<span class="mono">{n.nets.join(', ')}</span>{/if}{#if n.via}<span class="faint small via">behind <a class="client-link" href={clientPage(n.via)}>{clientName(n.via)}</a></span>{/if}</span>
            {#if n.name}<span class="mono faint small cidr">{#each n.nets as c (c)}<span>{c}</span>{/each}</span>{/if}
          </li>
        {/each}
      </ul>
    {:else}<p class="faint small">{none}</p>{/if}
  </div>
{/snippet}

<a class="back small" href="/clients">← All clients</a>

{#if error && !exists}
  <div class="banner bad" role="alert">Could not load the client: {error}</div>
{:else if loaded && !exists && !online && record && !record.first_seen}
  <section class="panel"><p class="empty">There is no client <span class="mono">{name}</span> on {currentServer()?.name ?? 'this server'}. <a href="/clients">See its clients</a>.</p></section>
{:else}
  <header class="head">
    <div class="who">
      <span class="avatar" class:on={online} aria-hidden="true">{label.slice(0, 1).toUpperCase()}</span>
      <div class="title">
        <h1>{label}</h1>
        <p class="sub">
          {#each pills as p (p.label)}<span class="pill {p.tone}">{p.label}</span>{/each}
          {#if info.always_on}<span class="tag" title="It should always be online">Always on</span>{/if}
          {#if em}<span class="pill bad">Emergency access, {timeLeft(em.until, now)} left</span>{/if}
          {#if label !== name}<span class="mono faint small" title="Config name">{name}</span>{/if}
          {#if record?.device}<span class="muted small" title="As the device reported at its last connect">{record.device}</span>{/if}
        </p>
      </div>
    </div>
    {#if exists}
      <div class="buttons admin-only">
        {#if vpn && usable}
          <a class="btn primary" href={apiURL(`/certs/${at}/ovpn`)} download="{name}.ovpn">Download profile</a>
        {:else if !vpn && usable}
          <button class="btn primary" onclick={() => peerConfig.show(name, peer.own_key)}>Show config</button>
        {/if}
        <button class="btn" onclick={() => (checking = true)}>Check</button>
        <details class="menu" bind:this={menu} ontoggle={placeMenu}>
          <summary class="btn">More</summary>
          <div class="menu-list">
            {#if vpn}
              {#if usable}<button onclick={pick(() => (mailing = true))}>Email the profile</button>
                <button onclick={pick(() => (linux = true))}>Set up on Linux</button>{/if}
              {#if online}<button onclick={pick(() => act('disconnect'))}>Disconnect</button>{/if}
              {#if cert.status !== 'revoked'}
                <button onclick={pick(() => (naming = true))}>Display name</button>
                <button onclick={pick(() => (netOpen = true))}>Network</button>
                <button onclick={pick(() => (twoFactor = true))}>Two-factor login</button>
                <button onclick={pick(() => ask('renew'))}>Renew</button>
              {/if}
              {#if !online || em}<button onclick={pick(openEmergency)}>{em ? 'Emergency access: change the time' : 'Emergency access'}</button>{/if}
              {#if cert.status === 'revoked'}<button onclick={pick(() => ask('unrevoke'))}>Unblock</button>{:else}<button class="danger" onclick={pick(() => ask('revoke'))}>Block</button>{/if}
              <button class="danger" onclick={pick(() => ask('delete'))}>Delete</button>
            {:else}
              {#if usable}
                <a href={apiURL(`/peers/${at}/conf`)} download="{name}.conf" onclick={() => (menu.open = false)}>Download config</a>
                {#if !peer.own_key}<button onclick={pick(() => peerConfig.email(name))}>Email the config</button>{/if}
                <button onclick={pick(() => (linux = true))}>Set up on Linux</button>
              {/if}
              <button onclick={pick(() => peerForm.openEdit(peer))}>Edit</button>
              {#if peer.disabled}<button onclick={pick(() => ask('enable'))}>Unblock</button>{:else}<button class="danger" onclick={pick(() => ask('disable'))}>Block</button>{/if}
              <button class="danger" onclick={pick(() => (removing = true))}>Delete</button>
            {/if}
          </div>
        </details>
      </div>
    {/if}
  </header>

  {#if loaded && !exists}
    {#if vpn && online}<div class="banner foreign">Trapdoor did not issue this client's certificate: it is from another certificate authority, or the name comes from <span class="mono">x509-username-field</span>. You can see its connections here, but not change the client.</div>
    {:else if vpn}<div class="banner warn">Trapdoor has no client with this name: it was deleted, or its certificate is from another certificate authority. Its history is still here.</div>
    {:else}<div class="banner warn">This client was deleted. Its history is still here.</div>{/if}
  {:else if refused?.revoked && !em && !online}
    <div class="banner bad trouble"><span><strong>Blocked, and its device is switched on:</strong> it tried to connect {triedText(refused)}. It cannot get in.</span></div>
  {:else if refused && !em && !online}
    <div class="banner warn trouble">
      <span><strong>Back, but cannot connect:</strong> {refusedWhy(refused)}. Last try {relative(refused.last)} from <span class="mono">{refused.ip}</span>.</span>
      <button class="btn small" onclick={openEmergency}>Emergency access</button>
    </div>
  {/if}

  <section class="facts" aria-label="At a glance">
    <div>
      {#if online}
        <span class="k">Online for</span><span class="v">{duration((now - new Date(live[0].connected_since)) / 1000)}</span>
        <span class="faint small">since {moment(live[0].connected_since)}</span>
      {:else}
        <span class="k">Last online</span><span class="v">{lastSeen ? relative(lastSeen, now) : record ? 'Never' : '–'}</span>
        {#if lastSeen}<span class="faint small">{dateTime(lastSeen)}</span>{/if}
      {/if}
    </div>
    <div>
      <span class="k">VPN address</span><span class="v addr">{address || '–'}</span>
      <span class="faint small">{peer || network?.static_ip ? 'always the same' : address ? 'for this connection' : 'given when it connects'}</span>
    </div>
    <div>
      <span class="k">Traffic this month</span><span class="v">{month ? bytes(month.download + month.upload) : '–'}</span>
      {#if month}<span class="faint small">↓ {bytes(month.download)} · ↑ {bytes(month.upload)}</span>{/if}
    </div>
    <div>
      <span class="k">Time online, 30 days</span><span class="v">{days?.pct != null ? `${days.pct}%` : '–'}</span>
      {#if month}<span class="faint small">{month.sessions} {month.sessions === 1 ? 'connection' : 'connections'} this month</span>{/if}
    </div>
    <div>
      <span class="k">Traffic in all</span><span class="v">{record ? bytes(record.total.download + record.total.upload) : '–'}</span>
      {#if record?.first_seen}<span class="faint small">since {date(record.first_seen)}</span>{/if}
    </div>
  </section>

  <div class="columns">
    <div class="col">
      {#if record && !record.first_seen && !online}
        <section class="panel">
          <div class="panel-head"><h2>No connections recorded</h2></div>
          <p class="empty">Its traffic, time online and connections show here once the device connects.</p>
        </section>
      {:else}
      <section class="panel">
        <div class="panel-head">
          <h2>Traffic</h2>
          <div class="seg" role="radiogroup" aria-label="Period">
            {#each periods as p (p.key)}<button role="radio" aria-checked={period.key === p.key} onclick={() => (period = p)}>{p.label}</button>{/each}
          </div>
        </div>
        <div class="panel-body">
          {#if traffic}
            <p class="sum"><strong>{bytes(traffic.total.download + traffic.total.upload)}</strong> <span class="muted">in total, {bytes(traffic.total.download)} down and {bytes(traffic.total.upload)} up</span></p>
            <BarChart series={traffic.series} group={traffic.group} />
          {/if}
        </div>
      </section>

      {#if days}
        <section class="panel">
          <div class="panel-head">
            <h2>Online, last 30 days</h2>
            <a class="small" href="/uptime?name={at}">Uptime details</a>
          </div>
          <div class="panel-body">
            <div class={{ days: true, calm: !info.always_on }} role="img" aria-label="Online {days.pct ?? 0}% of the time">
              {#each days.days as d (d.start)}
                <i class="day" class:future={!d.parts.length} title={dayText(d)}>{#each d.parts as p, k (k)}<i class="p {p.kind}" style="flex-basis: {p.frac * 100}%"></i>{/each}</i>
              {/each}
            </div>
            <div class="ends faint small"><span>{date(days.days[0]?.start)}</span><span>Today</span></div>
            <div class={{ legend: true, faint: true, small: true, calm: !info.always_on }}><span><i class="key on"></i>online</span><span><i class="key off"></i>not connected</span><span><i class="key none"></i>no record</span><span><i class="key"></i>server down</span></div>
          </div>
        </section>
      {/if}

      {#if currentServer()}<PlacesPanel query="server={encodeURIComponent(currentServer().id)}&name={at}" />{/if}

      <section class="panel">
        <div class="panel-head">
          <h2>Last connections</h2>
          {#if sessions.length > recent.length}<a class="small" href="/uptime?name={at}">All connections</a>{/if}
        </div>
        {#if recent.length === 0}
          <p class="empty">No connections in the last 30 days.</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead><tr><th>Connected</th><th>For</th><th class="hide-s">From</th><th class="num">Down</th><th class="num">Up</th></tr></thead>
              <tbody>
                {#each recent as s (s.connected_at + s.real_address)}
                  <tr>
                    <td class="nowrap" title={dateTime(s.connected_at)}>{moment(s.connected_at)}</td>
                    <td class="nowrap">{duration(s.duration_seconds)}{#if !s.disconnected_at}<span class="pill ok now">now</span>{/if}</td>
                    <td class="mono faint hide-s">{ipOf(s.real_address)}</td>
                    <td class="num nowrap">{bytes(s.download)}</td>
                    <td class="num nowrap">{bytes(s.upload)}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </section>
      {/if}
    </div>

    <div class="col">
      {#if exists && (owner || !readOnly())}
        <section class="panel belongs">
          <div class="panel-head"><h2>Belongs to</h2><button class="btn small" onclick={() => chooseOwner()}>{owner ? 'Change' : 'Choose'}</button></div>
          <p class="panel-body">{#if owner}{#if owner.id}<a class="owner" href={ownerPage(owner.id)}><OwnerIcon kind={owner.kind} />{owner.name}</a>{/if}{#if owner.device}<a class="owner" href={devicePage(owner.device.id)}><OwnerIcon kind="device" />{owner.device.name}</a>{/if}{:else}<span class="faint small">Nobody yet. Choose its device, person or place.</span>{/if}</p>
        </section>
      {/if}

      {#if exists && (info.note || !readOnly())}
        <section class="panel">
          <div class="panel-head"><h2>Note</h2><button class="btn small" onclick={() => (noting = true)}>{info.note ? 'Edit' : 'Add'}</button></div>
          {#if info.note}<p class="panel-body notes">{info.note}</p>
          {:else}<p class="panel-body faint small">What to know about this device, e.g. where it is and how to reach it.</p>{/if}
        </section>
      {/if}

      {#each live as s (s.client_id)}
        <section class="panel">
          <div class="panel-head"><h2>Connected now</h2>{#if s.emergency}<span class="pill bad">Emergency access</span>{/if}</div>
          <dl class="panel-body">
            {@render item('From', ipOf(s.real_address), true)}
            {@render item('VPN address', s.virtual_address || '–', true)}
            {@render item('This connection', `↓ ${bytes(s.bytes_sent)} · ↑ ${bytes(s.bytes_received)}`)}
            {#if s.cipher}{@render item('Cipher', s.cipher)}{/if}
            {#if peer?.connected}{@render item('Last handshake', relative(peer.last_handshake, now))}{/if}
          </dl>
        </section>
      {/each}

      {#if cert}
        <section class="panel">
          <div class="panel-head"><h2>Profile</h2><button class="btn small" onclick={() => (twoFactor = true)} disabled={cert.status === 'revoked'}>Change login</button></div>
          <dl class="panel-body">
            {@render item('Config name', name, true)}
            {#if cert.status === 'revoked'}
              {@render item('Blocked', dateTime(cert.revoked_at))}
            {:else}
              {@render item(cert.status === 'expired' ? 'Ended' : 'Valid until', `${date(cert.not_after)} (${relative(cert.not_after, now)})`)}
            {/if}
            {#if auth}{@render item('Login', loginText(auth))}{/if}
            {@render item('Email', email || 'not set')}
            {@render linuxRow()}
            {@render switches()}
            <div><dt>Certificate</dt><dd class="mono serial">{cert.serial}</dd></div>
          </dl>
          {#if older.length}
            <details class="older">
              <summary>{older.length} replaced {older.length === 1 ? 'certificate' : 'certificates'}</summary>
              <ul>{#each older as c (c.serial)}<li><span class="mono serial">{c.serial}</span><span class="faint small">{c.status === 'revoked' ? `blocked since ${date(c.revoked_at)}` : `until ${date(c.not_after)}`}</span></li>{/each}</ul>
            </details>
          {/if}
        </section>
      {:else if peer}
        <section class="panel">
          <div class="panel-head"><h2>Config</h2><button class="btn small" onclick={() => peerForm.openEdit(peer)}>Edit</button></div>
          <dl class="panel-body">
            {@render item('Config name', name, true)}
            {@render item('Added', date(peer.created_at))}
            {@render item('Works until', peer.expires_at ? `${date(peer.expires_at)} (${relative(peer.expires_at, now)})` : 'no end date')}
            {@render item('Preshared key', peer.preshared_key ? 'yes' : 'no')}
            {#if peer.own_key}{@render item('Private key', 'only on the device')}{/if}
            {@render item('DNS', (peer.dns ?? defaults?.dns)?.join(', ') || 'none')}
            {@render item('Keepalive', (peer.keepalive ?? defaults?.keepalive) ? `${peer.keepalive ?? defaults?.keepalive} s` : 'off')}
            {#if peer.mtu || defaults?.mtu}{@render item('MTU', peer.mtu || defaults.mtu)}{/if}
            {@render item('Email', email || 'not set')}
            {@render linuxRow()}
            {@render switches()}
            <div><dt>Public key</dt><dd class="mono serial">{peer.public_key}</dd></div>
          </dl>
        </section>
      {/if}

      {#if exists && (network || peer)}
        <section class="panel">
          <div class="panel-head">
            <h2>Network</h2>
            <button class="btn small" disabled={cert?.status === 'revoked'} onclick={() => (vpn ? (netOpen = true) : peerForm.openEdit(peer))}>Change</button>
          </div>
          <dl class="panel-body">
            {@render item('VPN address', peer ? peer.address : network.static_ip ? `${network.static_ip} (fixed)` : 'automatic')}
            {@render item('Internet traffic', nets.internet ? 'through the VPN' : 'not through the VPN')}
          </dl>
          {@render netlist('→ Can reach', nets.reach, nets.internet ? 'Everything the server lets it, no networks of its own.' : 'No networks besides the VPN itself.')}
          {@render netlist('⌂ Behind this client', nets.behind, 'None: a single device, not a router.')}
          {#each network?.warnings ?? [] as w (w)}<p class="note small">{w}</p>{/each}
        </section>
      {/if}

      {#if row}
        <section class="panel">
          <div class="panel-head"><h2>Limits</h2><button class="btn small" onclick={() => (limiting = true)}>Change</button></div>
          <dl class="panel-body">
            {@render item('Speed', speedPair(row.limit.down, row.limit.up))}
            {@render item('Usage limit', row.limit.quota_mb ? `${quotaText(row.limit.quota_mb)} a ${row.limit.period}` : 'none')}
            {#if pct != null}
              <div class="use">
                <span class="meter" class:warn={pct >= 80 && pct < 100} class:bad={pct >= 100}><i style="width: {Math.min(100, pct)}%"></i></span>
                <span class="small muted">{bytes(row.used)} used ({pct}%), starts over {resetsIn(row.period_end, now)}. Then: {overText(row.limit)}.</span>
              </div>
            {/if}
            {#if row.state === 'slowed' || row.state === 'blocked'}<div><dt>Now</dt><dd><span class="pill bad">{row.state}</span></dd></div>{/if}
            {#if row.cost}{@render item('Cost this month', money(row.cost, limits.server?.currency))}{/if}
          </dl>
        </section>
      {/if}

      {#if record?.addresses.length}
        <section class="panel">
          <div class="panel-head"><h2>Connects from</h2></div>
          <ul class="list panel-body">
            {#each record.addresses.slice(0, 5) as a (a.ip)}
              <li><span class="mono">{a.ip}</span><span class="faint small">{times(a.sessions)}, last {relative(a.last, now)}</span></li>
            {/each}
          </ul>
        </section>
      {/if}

      {#if record?.refused.length}
        <section class="panel">
          <div class="panel-head"><h2>Refused, last 30 days</h2></div>
          <ul class="list tries panel-body">
            {#each record.refused.slice(0, 5) as a (a.kind + a.ip)}
              {@const k = attemptKind(a)}
              <li><span class="pill {k.tone}" title={k.hint}>{k.label}</span><span class="faint small">{times(a.count)} from <span class="mono">{a.ip}</span>, last {relative(a.last, now)}</span></li>
            {/each}
          </ul>
        </section>
      {/if}
    </div>
  </div>
{/if}

<GiveDialog bind:this={giving} onsaved={loadOwner} />
<NoteDialog bind:open={noting} {name} {label} note={info.note} onsaved={(r) => (info = r)} />
{#if row}<LimitsDialog bind:open={limiting} {row} data={limits} onsaved={(d) => (limits = d)} />{/if}
<CheckClient bind:open={checking} {name} {label} />
<LinuxSetup bind:open={linux} {type} {name} {auth} onlogin={() => (twoFactor = true)} ownKey={!!peer?.own_key} dns={!!(peer?.dns ?? defaults?.dns)?.length} internet={!!nets?.internet} />
<CertConfirm bind:open={confirm.open} kind={confirm.kind} {name} ondone={(kind) => (kind === 'delete' ? navigate('/clients') : reload())} />
{#if vpn}
  <DisplayName bind:open={naming} {name} notes={cert?.notes ?? ''} onsaved={reload} />
  <NetworkDialog bind:open={netOpen} {name} {online} onsaved={reload} />
  <TwoFactor bind:open={() => twoFactor, (v) => { twoFactor = v; if (!v) details(); }} {name} />
  <EmergencyDialog bind:open={emergency.open} client={emergency.client} />
  <SendProfile bind:open={mailing} {name} {email} onsent={(to) => (email = to)} />
{:else}
  <PeerForm bind:this={peerForm} {peers} onsaved={reload} />
  <PeerConfig bind:this={peerConfig} emails={{ [name]: email }} onsent={(_, to) => (email = to)} />
  <PeerConfirm bind:open={removing} {name} ondone={() => navigate('/clients')} />
{/if}

<style>
  .back { display: inline-block; margin-bottom: var(--space-3); text-decoration: none; }
  .back:hover { text-decoration: underline; }
  .banner { margin-bottom: var(--space-4); }
  .foreign { background: var(--sunken); }
  .trouble { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--space-2) var(--space-3); }

  .head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--space-4); margin-bottom: var(--space-5); }
  .who { display: flex; align-items: center; gap: var(--space-4); min-width: 0; }
  .avatar {
    position: relative; flex: none; display: grid; place-items: center; width: 56px; height: 56px;
    border-radius: 50%; background: var(--sunken); color: var(--ink-2); font-size: var(--step-2); font-weight: 600;
  }
  .avatar.on { background: var(--accent-soft); color: var(--accent); }
  .avatar::after { content: ''; position: absolute; right: 1px; bottom: 1px; width: 14px; height: 14px; border: 3px solid var(--bg); border-radius: 50%; background: var(--ink-3); }
  .avatar.on::after { background: var(--ok); }
  .title { min-width: 0; }
  .title h1 { overflow-wrap: anywhere; }
  .sub { display: flex; flex-wrap: wrap; align-items: center; gap: 4px var(--space-2); margin-top: 6px; }
  .buttons { display: flex; align-items: center; gap: var(--space-2); }
  .buttons .menu { margin-left: 0; }

  .facts { display: grid; grid-template-columns: repeat(5, 1fr); margin-bottom: var(--space-5); border-top: 1px solid var(--line); border-bottom: 1px solid var(--line); }
  .facts > div { display: grid; gap: 2px; align-content: start; min-width: 0; padding: var(--space-4) var(--space-3) var(--space-4) 0; }
  .facts > div + div { padding-left: var(--space-4); border-left: 1px solid var(--line); }
  .k { font-size: var(--step--1); color: var(--ink-2); }
  .v { font-size: 1.3rem; font-weight: 500; letter-spacing: -0.01em; }

  .panel-head { align-items: center; }

  .seg { display: flex; flex-wrap: wrap; gap: 2px; padding: 2px; border-radius: var(--radius-s); background: var(--sunken); }
  .seg button { height: 28px; padding: 0 var(--space-3); border: 0; border-radius: 3px; background: transparent; color: var(--ink-2); font: inherit; font-size: var(--step--1); font-weight: 500; cursor: pointer; }
  .seg button:hover { color: var(--ink); }
  .seg button[aria-checked='true'] { background: var(--surface); color: var(--ink); box-shadow: 0 1px 2px rgb(0 0 0 / 12%); }
  .sum { margin-bottom: var(--space-3); }

  .days { display: flex; gap: 3px; height: 44px; }
  .day { flex: 1; display: flex; flex-direction: column-reverse; overflow: hidden; border-radius: 3px; box-shadow: inset 0 0 0 1px var(--line); }
  .day.future { opacity: 0.4; }
  .p { flex-shrink: 1; min-height: 4px; }
  .p.on, .key.on { background: var(--ok); }
  .p.off, .key.off { background: color-mix(in srgb, var(--bad) 30%, var(--sunken)); }
  .calm .p.off, .calm .key.off { background: color-mix(in srgb, var(--ink-3) 32%, var(--sunken)); }
  .p.none, .key.none { background: var(--sunken); }
  .ends { display: flex; justify-content: space-between; margin-top: 4px; }
  .legend { display: flex; flex-wrap: wrap; align-items: center; gap: 4px var(--space-4); margin-top: var(--space-2); }
  .legend span { display: inline-flex; align-items: center; gap: 6px; white-space: nowrap; }
  .key { width: 10px; height: 12px; border-radius: 2px; box-shadow: inset 0 0 0 1px var(--line); }

  .table-wrap { padding: var(--space-2) var(--space-3) var(--space-2); }
  .nowrap { white-space: nowrap; }
  .now { margin-left: var(--space-2); }

  dl { display: grid; gap: 10px; margin: 0; }
  dl > div:not(.use) { display: flex; justify-content: space-between; align-items: baseline; gap: var(--space-4); }
  dt { flex: none; max-width: 55%; color: var(--ink-2); font-size: var(--step--1); }
  dd { margin: 0; min-width: 0; text-align: right; overflow-wrap: anywhere; }
  dl > div:has(.switch) { align-items: center; }
  .switch { display: inline-flex; align-items: center; gap: var(--space-2); padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
  .switch:disabled { cursor: default; opacity: 0.7; }
  .switch i { position: relative; width: 36px; height: 20px; border-radius: 10px; background: var(--ink-3); transition: background 0.15s; }
  .switch i::after { content: ''; position: absolute; top: 2px; left: 2px; width: 16px; height: 16px; border-radius: 50%; background: var(--surface); transition: transform 0.15s; }
  .switch.on i { background: var(--ok); }
  .switch.on i::after { transform: translateX(16px); }
  .link { padding: 0; border: 0; background: none; color: var(--accent); font: inherit; text-decoration: underline; text-underline-offset: 2px; cursor: pointer; }
  .serial { font-size: 12px; color: var(--ink-3); overflow-wrap: anywhere; }
  .use { display: grid; gap: 6px; }
  .meter { height: 8px; border-radius: 4px; background: var(--sunken); overflow: hidden; }
  .meter i { display: block; height: 100%; background: var(--accent); }
  .meter.warn i { background: var(--warn); }
  .meter.bad i { background: var(--bad); }
  .owner { margin-right: var(--space-4); display: inline-flex; align-items: center; gap: var(--space-2); font-weight: 500; text-decoration: none; }
  .owner:hover { text-decoration: underline; }
  .notes { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.5; }
  .tag { padding: 1px 8px; border: 1px solid var(--line); border-radius: 6px; color: var(--ink-2); font-size: 12px; font-weight: 500; }
  .nets { margin: 0 var(--space-5); padding: var(--space-3) 0; border-top: 1px solid var(--line); }
  .nets:last-child { padding-bottom: var(--space-4); }
  .nets h3 { margin: 0 0 var(--space-2); font-size: var(--step--1); font-weight: 600; }
  .nets ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
  .nets li { display: flex; justify-content: space-between; align-items: baseline; gap: var(--space-3); }
  .nets li > span { min-width: 0; overflow-wrap: anywhere; }
  .via { display: block; }
  .cidr { display: grid; flex: none; text-align: right; }
  .note { padding: 0 var(--space-5) var(--space-4); color: var(--warn); }
  .older { padding: 0 var(--space-5) var(--space-4); font-size: var(--step--1); }
  .older summary { cursor: pointer; color: var(--ink-2); }
  .older ul { list-style: none; margin: var(--space-2) 0 0; padding: 0; display: grid; gap: var(--space-2); }
  .older li { display: grid; }
  .list { list-style: none; margin: 0; display: grid; gap: var(--space-3); }
  .list li { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: baseline; gap: 2px var(--space-3); }
  .tries li { justify-content: flex-start; }

  @media (max-width: 760px) {
    .buttons { width: 100%; }
    .buttons .btn.primary { flex: 1; justify-content: center; }
    .facts { grid-template-columns: 1fr 1fr; }
    .facts > div:nth-child(odd) { padding-left: 0; border-left: 0; }
    .facts > div:nth-child(n + 3) { border-top: 1px solid var(--line); }
    .facts > div:last-child { grid-column: 1 / -1; }
    .days { gap: 2px; }
    .hide-s, .now { display: none; }
    .panel-head:has(.seg) { flex-wrap: wrap; }
    .seg button { padding: 0 var(--space-2); }
    th, td { padding-inline: 6px; font-size: var(--step--1); }
  }
</style>

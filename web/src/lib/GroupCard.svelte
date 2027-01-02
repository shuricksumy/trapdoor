<script>
  // A server group as one card: its servers, where clients reach them, and
  // what can be done with each. On the Servers page and the Server page.
  import { api, reloadServers } from './api.js';
  import { readOnly, toast } from './state.svelte.js';
  import { away, memberName, memberState, remoteText } from './group.js';
  import { machines, nodeOf } from './location.js';
  import { relative } from './format.js';
  import AddGroupServer from './AddGroupServer.svelte';
  import Dialog from './Dialog.svelte';
  import GroupNeeds from './GroupNeeds.svelte';
  import GroupNotes from './GroupNotes.svelte';

  // sv: the group's server from GET /servers; onchange: read it again; onopen: show its pages.
  let { sv, onchange, onopen = null } = $props();
  const formId = $props.id();
  const g = $derived(sv.group);
  const name = (id) => memberName(g, id, (h) => nodeOf(h).name);
  let adder = $state();
  let busy = $state('');
  let asking = $state({ what: '', m: null }); // stop, restart, remove, rename, ungroup
  let newName = $state('');
  let offline = $state(''); // why a server could not be removed there

  export const add = () => adder.show(sv);

  async function run(id, done, fn) {
    busy = id;
    try {
      const r = await fn();
      asking = { what: '', m: null };
      toast(r?.note || done);
      return true;
    } catch (e) {
      if (asking.what === 'remove' && e.status >= 500) offline = e.message;
      else toast(e.message, 'bad');
    } finally {
      busy = '';
      await Promise.all([onchange?.(), reloadServers()]).catch(() => {});
    }
  }
  const at = (m) => `/servers/${encodeURIComponent(m.id)}`;
  const start = (m) => run(m.id, `${name(m.id)} started.`, () => api(`${at(m)}/start`, { method: 'POST' }));
  const stop = (m) => run(m.id, `${name(m.id)} stopped.`, () => api(`${at(m)}/stop`, { method: 'POST' }));
  const restart = (m) =>
    run(m.id, `${name(m.id)} restarted.`, async () => {
      const r = await api(`${at(m)}/server/restart`, { method: 'POST', body: { rollback: true } });
      if (!r.ok) throw new Error(r.error);
      await api(`/groups/${g.id}/sync`, { method: 'POST' });
    });
  const remove = (m, force) => run(m.id, `${name(m.id)} is no longer in the group.`, () => api(`/groups/${g.id}/servers/${encodeURIComponent(m.id)}${force ? '?force=1' : ''}`, { method: 'DELETE' }));
  const rename = () => run('name', 'Renamed.', () => api(`/groups/${g.id}`, { method: 'PUT', body: { name: newName.trim() } }));
  const ungroup = () => run('name', 'The server is on its own again.', () => api(`/groups/${g.id}`, { method: 'DELETE' }));
  function ask(what, m = null) {
    offline = '';
    newName = g.name;
    asking = { what, m };
  }

  // The admin's own files on every other server of the group.
  let filesOpen = $state(false);
  let checking = $state(false);
  let needs = $state({}); // server id → its answer, or { error }
  async function checkFiles() {
    filesOpen = checking = true;
    await Promise.all(g.servers.filter((m) => !m.main).map(async (m) => {
      const n = await api(`/groups/${g.id}/needs?${new URLSearchParams({ server: m.id })}`).catch((e) => ({ error: e.message }));
      needs[m.id] = n;
    }));
    // what was missing is there: no need to wait for the next try
    if (g.servers.some((m) => m.config_error && needs[m.id]?.ready)) await api(`/groups/${g.id}/sync`, { method: 'POST' }).catch(() => {});
    await onchange?.();
    checking = false;
  }

  const others = $derived(g.servers.length > 1);
  const moreNodes = $derived(machines().flatMap((m) => m.nodes).length > 1);
</script>

<section class="panel group-card">
  <div class="panel-head">
    <h2><span class="tag">Server group</span>
      {#if onopen}<button class="link" onclick={() => onopen(sv)}>{g.name}</button>{:else}{g.name}{/if}
    </h2>
    {#if !readOnly()}
      <div class="head-actions">
        <button class="btn small ghost" onclick={() => ask('rename')}>Rename</button>
        {#if !others}<button class="btn small ghost" onclick={() => ask('ungroup')}>Undo the group</button>{/if}
        <button class="btn small primary" onclick={add}>Add a server</button>
      </div>
    {/if}
  </div>
  <p class="about muted">
    {#if others && g.outside_ca}
      Clients with a certificate of your own CA can connect to every server. Create and block them in that CA, and put each new list of blocked clients on every node.
    {:else if others}
      {sv.clients} {sv.clients === 1 ? 'client' : 'clients'}, the same on every server. Each has one profile with {g.servers.length} addresses; when its server stops, it connects to another one.
    {:else}
      One server so far. Add another one{moreNodes ? ' on a different node' : ''}, and every client can use both.
    {/if}
  </p>
  {#if others && g.own_files}
    <div class="own">
      <span>This group uses files of your own. trapdoor does not copy them: keep them the same on every node.</span>
      {#if !readOnly()}<button class="btn small" onclick={checkFiles}>Check the files</button>{/if}
    </div>
  {/if}
  <div class="notes"><GroupNotes {sv} /></div>
  <div class="table-wrap">
    <table>
      <thead>
        <tr><th>Node</th><th>Address for clients</th><th>State</th><th class="num">Connected</th><th>Clients and settings</th><th><span class="sr">Actions</span></th></tr>
      </thead>
      <tbody>
        {#each g.servers as m (m.id)}
          {@const st = memberState(m)}
          <tr>
            <td data-label="Node">
              <strong>{name(m.id)}</strong>{#if m.main}<span class="main" title="It has the key that signs certificates">Main</span>{/if}
              <span class="faint small block">{nodeOf(m.host ?? '').machine}{m.subnet ? ` · ${m.subnet}` : ''}</span>
            </td>
            <td data-label="Address" class="mono">{remoteText(m.remote) || '–'}</td>
            <td data-label="State"><span class="pill {st.key}" title={m.mgmt_error ?? ''}>{st.label}</span></td>
            <td data-label="Connected" class="num">{m.connected < 0 || st.key !== 'ok' ? '–' : m.connected}</td>
            <td data-label="Clients and settings">
              {#if m.main}<span class="faint">changed here</span>
              {:else if m.config_error}{#if readOnly()}<span class="warn">old settings</span>{:else}<button class="link warn" onclick={checkFiles}>old settings: see why</button>{/if}
              {:else if m.synced}<span class="ok">up to date</span>
              {:else if m.sync_error}<span class="warn">waiting</span>{#if m.synced_at}<span class="faint small block">updated {relative(m.synced_at)}</span>{/if}
              {:else}<span class="faint">checking…</span>{/if}
            </td>
            <td class="actions">
              {#if !readOnly()}
                {#if m.stopped}
                  <button class="btn small" disabled={!!busy} onclick={() => start(m)}>{busy === m.id ? 'Starting…' : 'Start'}</button>
                {:else if !away(m)}
                  {#if m.restart_pending}<button class="btn small primary" disabled={!!busy} onclick={() => ask('restart', m)}>{busy === m.id ? 'Restarting…' : 'Restart'}</button>{/if}
                  <button class="btn small" disabled={!!busy} onclick={() => ask('stop', m)}>Stop</button>
                {/if}
                {#if !m.main}<button class="btn small ghost danger" disabled={!!busy} onclick={() => ask('remove', m)}>Remove</button>{/if}
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
</section>

<AddGroupServer bind:this={adder} ondone={onchange} />

<Dialog bind:open={filesOpen} title="Is everything there?" wide>
  {#each g.servers.filter((m) => !m.main) as m (m.id)}
    {@const n = needs[m.id]}
    {#if n?.error}<div class="banner bad">{name(m.id)} does not answer: {n.error}</div>
    {:else if n}
      <GroupNeeds needs={n} node={name(m.id)} {checking} oncheck={checkFiles} />
      {#if n.ready && m.config_error}<div class="banner warn">{name(m.id)} keeps its old settings: {m.config_error}</div>
      {:else if n.ready && !n.custom && !n.outside_ca}<p>{name(m.id)} needs no files of your own.</p>{/if}
    {/if}
  {/each}
  {#if checking && !Object.keys(needs).length}<p class="muted">Asking the nodes…</p>{/if}
  {#snippet actions()}<button class="btn primary" onclick={() => (filesOpen = false)}>Close</button>{/snippet}
</Dialog>

<Dialog bind:open={() => asking.what === 'stop' || asking.what === 'restart', (v) => !v && (asking.what = '')} title="{asking.what === 'stop' ? 'Stop' : 'Restart'} the server on {asking.m ? name(asking.m.id) : ''}?">
  <p>{#if others}Its clients are disconnected and connect to another server of the group, if their profile has it.{:else}Its clients are disconnected.{/if}</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (asking.what = '')}>Cancel</button>
    <button class="btn primary" disabled={!!busy} onclick={() => (asking.what === 'stop' ? stop : restart)(asking.m)}>{busy ? 'One moment…' : asking.what === 'stop' ? 'Stop server' : 'Restart server'}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={() => asking.what === 'remove', (v) => !v && (asking.what = '')} title="Remove {asking.m ? name(asking.m.id) : ''} from the group?">
  <p>OpenVPN stops there, its copy of the clients is deleted, and its address leaves the client profiles. The clients stay, and use the other {g.servers.length > 2 ? 'servers' : 'server'}.</p>
  {#if offline}
    <div class="banner bad" role="alert">It does not answer: {offline}</div>
    <p>It can be removed from the group anyway. Its OpenVPN then keeps running with the clients it knows, also those revoked later, until you stop it on that machine.</p>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (asking.what = '')}>Cancel</button>
    <button class="btn danger solid" disabled={!!busy} onclick={() => remove(asking.m, !!offline)}>{busy ? 'Removing…' : offline ? 'Remove anyway' : 'Remove from the group'}</button>
  {/snippet}
</Dialog>

<Dialog bind:open={() => asking.what === 'rename', (v) => !v && (asking.what = '')} title="Rename the group">
  <form id={formId} onsubmit={(e) => { e.preventDefault(); rename(); }}>
    <label class="field"><span>Name</span><input bind:value={newName} maxlength="60" required /></label>
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (asking.what = '')}>Cancel</button>
    <button class="btn primary" type="submit" form={formId} disabled={!!busy || !newName.trim()}>Save</button>
  {/snippet}
</Dialog>

<Dialog bind:open={() => asking.what === 'ungroup', (v) => !v && (asking.what = '')} title="Undo the group?">
  <p>The server stays as it is, with all its clients.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (asking.what = '')}>Cancel</button>
    <button class="btn primary" disabled={!!busy} onclick={ungroup}>Undo the group</button>
  {/snippet}
</Dialog>

<style>
  .group-card { margin-bottom: var(--space-5); }
  .panel-head { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); flex-wrap: wrap; }
  .head-actions { display: flex; gap: var(--space-2); flex-wrap: wrap; }
  .tag { margin-right: var(--space-1); font-size: var(--step--1); font-weight: 500; color: var(--ink-3); text-transform: uppercase; letter-spacing: 0.04em; }
  .link { padding: 0; border: 0; background: none; color: var(--ink); font: inherit; cursor: pointer; }
  .link:hover { text-decoration: underline; }
  .about { margin: 0; padding: var(--space-3) var(--space-5) var(--space-4); }
  .own { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2) var(--space-4); flex-wrap: wrap; margin: 0 var(--space-5) var(--space-4); padding: var(--space-2) var(--space-3); border-radius: var(--radius-m); background: var(--accent-soft); color: var(--ink); font-size: var(--step--1); }
  .link.warn { color: var(--warn); text-decoration: underline dotted; text-underline-offset: 3px; }
  .notes { padding: 0 var(--space-5); }
  .main { margin-left: var(--space-2); padding: 1px 7px; border-radius: 999px; background: var(--accent-soft); color: var(--accent); font-size: 12px; font-weight: 600; }
  .block { display: block; }
  td { vertical-align: middle; }
  td:first-child, th:first-child { padding-left: var(--space-5); }
  td:last-child { padding-right: var(--space-5); }
  .num { text-align: right; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .actions { text-align: right; white-space: nowrap; }
  .actions .btn { margin-left: var(--space-1); }
  .btn.danger:not(.solid) { color: var(--bad); }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
  @media (max-width: 760px) {
    .about, .notes { padding-left: var(--space-4); padding-right: var(--space-4); }
    .own { margin-left: var(--space-4); margin-right: var(--space-4); }
    thead { display: none; }
    table, tbody, tr, td { display: block; }
    tr { padding: var(--space-3) var(--space-4); border-bottom: 1px solid var(--line); }
    td, td:first-child, td:last-child { padding: 2px 0; border: 0; text-align: left; }
    td[data-label]:not([data-label='Node'])::before { content: attr(data-label) ': '; color: var(--ink-3); font-size: var(--step--1); }
    .num, .actions { text-align: left; }
    .actions { padding-top: var(--space-2); }
    .actions .btn:first-child { margin-left: 0; }
  }
</style>

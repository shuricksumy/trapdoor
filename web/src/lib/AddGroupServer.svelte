<script>
  // Adds a server to a group: where, and the address clients reach it at.
  import { api, reloadServers } from './api.js';
  import { canRun, machines, nodeOf } from './location.js';
  import { leftOutText, newMember, nextSubnet } from './group.js';
  import { servers, toast } from './state.svelte.js';
  import Dialog from './Dialog.svelte';
  import GroupNeeds from './GroupNeeds.svelte';

  let { ondone } = $props();
  const formId = $props.id();
  let open = $state(false);
  let sv = $state(null); // the group's server
  let list = $state([]); // every server, for free ids, ports and networks
  let f = $state({ node: '', host: '', publicPort: 1194, port: '', subnet: '', server: '', id: '' });
  let fixed = $state(0); // the only port the container has
  let busy = $state(false);
  let error = $state('');
  let result = $state(null);
  let needs = $state(null); // the admin's own files that the node must have
  let checking = $state(false);
  let asked = 0;

  export async function show(server) {
    sv = server;
    result = null;
    error = '';
    list = servers.list;
    const used = new Set(server.group.servers.map((m) => m.host ?? ''));
    const nodes = machines().flatMap((m) => m.nodes).filter((n) => !n.error && canRun('openvpn', n.key));
    f.host = '';
    f.subnet = nextSubnet(list, server);
    pick((nodes.find((n) => !used.has(n.key)) ?? nodes[0])?.key ?? '');
    open = true;
  }

  async function pick(node) {
    const m = newMember(list, node);
    Object.assign(f, { node, server: m.server, id: m.id, publicPort: m.port, port: '' });
    fixed = 0;
    needs = null;
    check();
    if (!m.server) return;
    try {
      const st = await api(`/servers/${encodeURIComponent(m.server)}/setup`);
      if (f.server !== m.server) return; // another node was picked meanwhile
      fixed = st.fixed_port ?? 0;
      if (fixed) f.publicPort = st.defaults?.public_port || fixed;
    } catch {
      /* the server says so when it is added */
    }
  }

  // Before anything is set up: does the node have what the main server uses?
  async function check() {
    if (!sv?.group || !canRun('openvpn', f.node)) return;
    const mine = ++asked;
    checking = true;
    try {
      const q = f.server ? { server: f.server } : { host: f.node, id: f.id };
      const n = await api(`/groups/${sv.group.id}/needs?${new URLSearchParams(q)}`);
      if (mine === asked) needs = n;
    } catch (e) {
      // without an answer the server itself says what is missing when it is added
      if (mine === asked && needs) toast(`${nodeOf(f.node).name} does not answer yet: ${e.message}`, 'bad');
    } finally {
      if (mine === asked) checking = false;
    }
  }

  const node = $derived(nodeOf(f.node));
  const own = $derived(sv?.group?.servers.some((m) => (m.host ?? '') === f.node));
  const port = $derived(fixed || Number(f.port) || Number(f.publicPort));

  const like = (subnet) => (subnet || '10.8.0.0/24').replace(/\.\d+\/\d+$/, '') + '.11';

  async function add(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const body = { public_host: f.host.trim(), public_port: Number(f.publicPort), port, subnet: f.subnet.trim() };
      if (f.server) body.server = f.server;
      else Object.assign(body, { host: f.node, id: f.id, name: sv.group.name });
      result = await api(`/groups/${sv.group.id}/servers`, { method: 'POST', body });
      await reloadServers();
      ondone?.();
    } catch (e2) {
      error = e2.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open title={result ? 'The server is in the group' : `Add a server to ${sv?.group?.name ?? 'the group'}`} wide>
  {#if result}
    {#if !result.running}<div class="banner warn">{result.message}</div>{/if}
    {#each result.warnings ?? [] as w (w.message)}<div class="banner warn">{w.message}</div>{/each}
    <p>{needs?.outside_ca ? 'It lets in the same clients as the main server.' : 'It has every client of the group.'} Two things are left to do:</p>
    <ol>
      <li><strong>Open the port.</strong> {(sv?.proto || 'udp').toUpperCase()} {f.publicPort} on node {node.name} must be reachable from outside: published by its VPN container in the compose file{f.publicPort === port ? '' : ` (to port ${port} in the container)`} and open in the firewall or router.</li>
      {#if needs?.outside_ca}
        <li><strong>Add this address to your clients' profiles:</strong> <code class="mono">remote {f.host.trim()} {f.publicPort}</code>. Their certificates are from your own CA, so trapdoor does not make their profiles. Old profiles keep working, with the servers they know.</li>
      {:else}
        <li><strong>Give the clients their new profile.</strong> The Clients page shows who still has the old one. Old profiles keep working, with the servers they know.</li>
      {/if}
    </ol>
  {:else}
    <form id={formId} onsubmit={add}>
      {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
      <label class="field">
        <span>Node</span>
        <select bind:value={() => f.node, pick}>
          {#each machines() as m (m.machine)}
            <optgroup label="Machine {m.machine}">
              {#each m.nodes as n (n.key)}<option value={n.key} disabled={!!n.error || !canRun('openvpn', n.key)}>node {n.name}{n.error ? ' (not reachable)' : ''}</option>{/each}
            </optgroup>
          {/each}
        </select>
        {#if own}<span class="hint">This node already has a server of the group: when the node is down, both are.{#if !servers.hosts.length} <a href="/nodes">Add a node</a> first to have them on two machines.{/if}</span>{/if}
      </label>
      <GroupNeeds {needs} node={node.name} {checking} oncheck={check} />
      <div class="grid">
        <label class="field">
          <span>Public address</span>
          <input bind:value={f.host} placeholder="vpn2.example.com" autocomplete="off" autocapitalize="none" spellcheck="false" required />
          <span class="hint">Where clients reach this node. It is added to their profiles.</span>
        </label>
        <label class="field">
          <span>Port</span>
          <input type="number" min="1" max="65535" bind:value={f.publicPort} required />
          <span class="hint">{(sv?.proto || 'udp').toUpperCase()}, as on the main server.</span>
        </label>
      </div>
      <details>
        <summary>Advanced</summary>
        <div class="grid">
          <label class="field">
            <span>VPN network</span>
            <input class="mono" bind:value={f.subnet} spellcheck="false" autocomplete="off" required />
            <span class="hint">Each server has its own. Fixed addresses keep their last number: {like(sv?.subnet)} on the main server is {like(f.subnet)} here.</span>
          </label>
          {#if !fixed}
            <label class="field">
              <span>Port in the container</span>
              <input type="number" min="1" max="65535" bind:value={f.port} placeholder={String(f.publicPort)} />
              <span class="hint">Only when it differs from the public one.</span>
            </label>
          {/if}
        </div>
      </details>
      <p class="summary">Sets up OpenVPN on <strong>node {node.name}</strong> with the clients, settings and access rules of {sv?.group?.name}. The key that signs certificates stays on the main server.{#if leftOutText(needs)}<br /><span class="small">{leftOutText(needs)}</span>{/if}</p>
    </form>
  {/if}
  {#snippet actions()}
    {#if result}
      <button class="btn primary" onclick={() => (open = false)}>Done</button>
    {:else}
      <button class="btn" onclick={() => (open = false)}>Cancel</button>
      <button class="btn primary" type="submit" form={formId} disabled={busy || needs?.ready === false || !f.host.trim() || !canRun('openvpn', f.node)}>{busy ? 'Setting up…' : 'Add server'}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  form { display: grid; gap: var(--space-4); }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-4); align-items: start; }
  details summary { cursor: pointer; color: var(--ink-2); font-weight: 500; }
  details .grid { margin-top: var(--space-3); }
  .summary { margin: 0; padding: var(--space-3) var(--space-4); border-radius: 10px; background: var(--sunken); color: var(--ink-2); }
  .summary strong { color: var(--ink); }
  ol { display: grid; gap: var(--space-2); margin: 0; padding-left: 1.3em; }
  p { margin: 0; }
  @media (max-width: 600px) { .grid { grid-template-columns: 1fr; } }
</style>

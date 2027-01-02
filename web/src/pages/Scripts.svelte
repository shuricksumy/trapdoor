<script>
  // Scripts that run when a client goes online or offline: the list of every
  // node, and one script's page (?node=…&name=…, ?new=1).
  import AdminNav from '../lib/AdminNav.svelte';
  import ScriptEditor from '../lib/ScriptEditor.svelte';
  import Switch from '../lib/Switch.svelte';
  import { api, poll } from '../lib/api.js';
  import { ruleOf, scopeText, scriptPage, scriptPath, scriptState } from '../lib/clientScripts.js';
  import { relative } from '../lib/format.js';
  import { nodeOf } from '../lib/location.js';
  import { route, servers, toast } from '../lib/state.svelte.js';

  let nodes = $state(null);
  let error = $state('');
  let busy = $state('');

  const load = () => api('/client-scripts').then((n) => ((nodes = n), (error = '')), (e) => (error = e.message));
  $effect(() => poll(load, 10000));

  const editing = $derived(route.query.has('name') || route.query.has('new'));
  const key = $derived(route.query.has('new') ? 'new' : `${route.query.get('node')}/${route.query.get('name')}`);
  const many = $derived((nodes?.length ?? 0) > 1);
  const canAdd = $derived(nodes?.some((n) => n.editable));
  const nothing = $derived(nodes && !nodes.some((n) => n.scripts.length));
  const serverName = (id) => servers.list.find((s) => s.id === id)?.name ?? id;

  async function turn(node, s, on) {
    busy = `${node}/${s.name}`;
    try {
      s.rule = await api(`${scriptPath(node, s.name)}/rule`, { method: 'PUT', body: { ...ruleOf(s.rule), on } });
      toast(on ? `${s.name} is on.` : `${s.name} is off.`);
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = '';
    }
  }
</script>

<AdminNav />
{#if editing}
  {#if nodes}
    {#key key}<ScriptEditor {nodes} node={route.query.get('node') === '-' ? '' : (route.query.get('node') ?? '')} name={route.query.get('name') ?? ''} onchange={load} />{/key}
  {:else if error}<div class="banner bad" role="alert">{error}</div>{:else}<p class="muted">Loading…</p>{/if}
{:else}
  <header class="head">
    <div>
      <h1>Scripts</h1>
      <p class="muted">Your own bash script runs when a client goes online or offline: switch on the lights, send a message, open a ticket.</p>
    </div>
    {#if canAdd}<a class="btn primary" href="/scripts?new=1">New script</a>{/if}
  </header>

  <ol class="flow" aria-label="How it works">
    <li><span class="ico" aria-hidden="true">📱</span><span><strong>A client comes or goes</strong><small>OpenVPN, WireGuard or AmneziaWG</small></span></li>
    <li><span class="ico" aria-hidden="true">🔎</span><span><strong>trapdoor checks the rule</strong><small>which event, and for whom</small></span></li>
    <li><span class="ico mono" aria-hidden="true">$_</span><span><strong>Your script runs</strong><small>it knows who, from where and how long</small></span></li>
  </ol>

  {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
  {#if !nodes && !error}<p class="muted">Loading…</p>{/if}
  {#each nodes ?? [] as n (n.node)}
    <section aria-label={`Scripts on ${nodeOf(n.node).name}`}>
      {#if many}<h2>Node {nodeOf(n.node).name}{#if nodeOf(n.node).machine}{' '}<span class="muted small">{nodeOf(n.node).machine}</span>{/if}</h2>{/if}
      {#if n.error}
        <div class="banner warn">{n.error}</div>
      {:else}
        {#if !n.editable}
          <p class="note small muted">
            Read-only on this node: put <code>.sh</code> files into <code>{n.dir}</code> (in the agent's container), and switch them on here.
            To write them in this web UI, set <code>TD_SCRIPTS=on</code> in the node's <code>.env</code>.
          </p>
        {/if}
        {#if n.scripts.length}
          <ul class="cards">
            {#each n.scripts as s (s.name)}
              {@const [cls, word, why] = scriptState(s)}
              {@const rule = ruleOf(s.rule)}
              <li class="panel card" class:dim={!s.rule.on}>
                <div class="top">
                  <a class="name mono" href={scriptPage(n.node, s.name)}>{s.name}</a>
                  <Switch on={s.rule.on} label={`Run ${s.name}`} text={false} disabled={busy === `${n.node}/${s.name}` || (!s.rule.on && !!s.problem)} onchange={(on) => turn(n.node, s, on)} />
                </div>
                <div class="tags">
                  <span class="pill {cls}">{word}</span>
                  {#if rule.online}<span class="tag">🟢 online</span>{/if}
                  {#if rule.offline}<span class="tag">🔴 offline</span>{/if}
                </div>
                <p class="small muted">For {scopeText(rule, serverName)}</p>
                {#if why}<p class="small why">{why}</p>{/if}
                <div class="foot">
                  {#if s.runs.length}
                    <span class="dots" role="img" aria-label={`${s.runs.filter((r) => r.ok).length} of the last ${s.runs.length} runs went well`}>
                      {#each s.runs.slice(0, 20).reverse() as r (r.id)}<i class:bad={!r.ok} title={`${r.client} ${r.event}, ${relative(r.time)}: ${r.ok ? 'OK' : r.error}`}></i>{/each}
                    </span>
                    <span class="faint small">{relative(s.runs[0].time)}</span>
                  {:else}<span class="faint small">Has not run yet</span>{/if}
                  <a class="btn small" href={scriptPage(n.node, s.name)}>Open</a>
                </div>
              </li>
            {/each}
          </ul>
        {:else if many || !canAdd}<p class="muted small">No scripts yet.</p>{/if}
      {/if}
    </section>
  {/each}
  {#if nothing && canAdd}
    <div class="panel empty start">
      <strong>No scripts yet</strong>
      <p class="muted">Start from an example, press Test to see what it does, then switch it on.</p>
      <a class="btn primary" href="/scripts?new=1">Write the first one</a>
    </div>
  {/if}
{/if}

<style>
  .head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); margin-bottom: var(--space-4); }
  .head p { margin-top: var(--space-1); max-width: 72ch; }
  .head .btn { flex: none; }
  .flow { display: grid; grid-template-columns: repeat(3, 1fr); gap: var(--space-5); margin: 0 0 var(--space-5); padding: 0; list-style: none; }
  .flow li { position: relative; display: flex; align-items: center; gap: var(--space-3); padding: var(--space-3) var(--space-4); border-radius: var(--radius-m); background: var(--accent-soft); }
  .flow li + li::before { content: '→'; position: absolute; left: calc(var(--space-5) * -1); width: var(--space-5); text-align: center; color: var(--accent); font-weight: 600; }
  .flow strong { display: block; font-weight: 600; line-height: 1.3; }
  .flow small { color: var(--ink-2); font-size: var(--step--1); }
  .ico { display: grid; place-items: center; flex: none; width: 36px; height: 36px; border-radius: 10px; background: var(--surface); color: var(--accent); font-weight: 600; }
  section { margin-bottom: var(--space-5); }
  h2 { margin-bottom: var(--space-3); }
  h2 span { font-weight: 400; }
  .note { margin-bottom: var(--space-3); max-width: 90ch; overflow-wrap: anywhere; }
  .cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(290px, 1fr)); gap: var(--space-4); margin: 0; padding: 0; list-style: none; }
  .card { display: grid; grid-template-rows: auto auto 1fr; gap: var(--space-2); padding: var(--space-4); border-top: 3px solid var(--accent); }
  .card.dim { border-top-color: var(--line); }
  .top, .foot { display: flex; align-items: center; gap: var(--space-3); }
  .top { justify-content: space-between; }
  .name { min-width: 0; overflow-wrap: anywhere; color: var(--ink); font-weight: 600; text-decoration: none; }
  .name:hover { color: var(--accent); text-decoration: underline; }
  .tags { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); }
  .tag { padding: 1px 8px; border-radius: 999px; background: var(--sunken); color: var(--ink-2); font-size: var(--step--1); }
  .why { color: var(--bad); overflow-wrap: anywhere; }
  .foot { margin-top: var(--space-1); padding-top: var(--space-3); border-top: 1px solid var(--line); }
  .foot .btn { margin-left: auto; }
  .dots { display: inline-flex; align-items: center; gap: 2px; }
  .dots i { width: 5px; height: 14px; border-radius: 2px; background: var(--ok); }
  .dots i.bad { background: var(--bad); }
  .start { display: grid; justify-items: center; gap: var(--space-3); text-align: center; }
  @media (max-width: 760px) {
    .flow { grid-template-columns: 1fr; gap: var(--space-5); }
    .flow li { padding: var(--space-2) var(--space-3); }
    .flow li + li::before { content: '↓'; left: 0; top: calc(var(--space-5) * -1); width: 100%; height: var(--space-5); line-height: var(--space-5); }
  }
</style>

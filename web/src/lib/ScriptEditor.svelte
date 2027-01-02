<script>
  // One client script: its code, when it runs, a test and the last runs.
  import { onMount } from 'svelte';
  import ConnectionPicker from './ConnectionPicker.svelte';
  import Dialog from './Dialog.svelte';
  import ScriptRuns from './ScriptRuns.svelte';
  import ShellEditor from './ShellEditor.svelte';
  import Switch from './Switch.svelte';
  import { api } from './api.js';
  import { errorLine, examples, freeName, nameProblem, ruleOf, scopeText, scriptPath, variables } from './clientScripts.js';
  import { nodeOf } from './location.js';
  import { keyOf, labelOf } from './owners.js';
  import { navigate, setQuery, toast } from './state.svelte.js';

  // nodes: GET /client-scripts, refreshed by the page; name '' = a new script.
  let { nodes, node: firstNode, name: firstName, onchange } = $props();
  // svelte-ignore state_referenced_locally -- the page makes a new editor for another script
  let name = $state(firstName);
  // svelte-ignore state_referenced_locally
  let node = $state(name ? firstNode : (nodes.find((n) => n.editable && n.node === firstNode) ?? nodes.find((n) => n.editable))?.node ?? '');
  const on = $derived(nodes.find((n) => n.node === node));
  const stored = $derived(on?.scripts.find((s) => s.name === name));
  const taken = $derived(on?.scripts.map((s) => s.name) ?? []);
  const editable = $derived(!!on?.editable && !stored?.missing);

  // svelte-ignore state_referenced_locally
  let code = $state(stored?.content ?? examples[0].code);
  // svelte-ignore state_referenced_locally
  let base = $state({ content: stored?.content ?? '', version: stored?.version ?? '' }); // what is being edited
  // svelte-ignore state_referenced_locally
  let newName = $state(freeName(examples[0].name, taken));
  // svelte-ignore state_referenced_locally
  let rule = $state(structuredClone($state.snapshot(ruleOf(stored?.rule))));
  // svelte-ignore state_referenced_locally
  let savedRule = $state(JSON.stringify(ruleOf(stored?.rule)));
  // svelte-ignore state_referenced_locally
  let chosenOnly = $state(rule.servers.length + rule.clients.length > 0);
  let picked = $state(new Set());
  // svelte-ignore state_referenced_locally
  picked = new Set(rule.clients);

  let page = $state(null); // every server's clients
  let editor = $state();
  let busy = $state('');
  let error = $state('');
  let result = $state(null);
  let test = $state({ event: 'online', client: '' });
  let remove = $state(false);

  onMount(() => {
    api('/owners').then((p) => (page = p), () => {});
  });

  const clients = $derived(page ? [...page.owners.flatMap((o) => o.clients), ...page.devices.flatMap((d) => d.clients), ...page.free] : []);
  const unique = $derived([...new Map(clients.map((c) => [keyOf(c), c])).values()].sort((a, b) => labelOf(a).localeCompare(labelOf(b))));
  const labels = $derived(new Map(unique.map((c) => [keyOf(c), labelOf(c)])));
  const wanted = $derived({ ...rule, servers: chosenOnly ? rule.servers : [], clients: chosenOnly ? [...picked].sort() : [] });
  const codeChanged = $derived(editable && (!name || code !== base.content));
  const ruleChanged = $derived(JSON.stringify(wanted) !== savedRule);
  const changed = $derived(codeChanged || ruleChanged);
  const elsewhere = $derived(!!stored && !!base.version && stored.version !== base.version);
  const badName = $derived(name ? '' : nameProblem(newName, taken));
  const problem = $derived(
    wanted.on && !wanted.online && !wanted.offline ? 'Choose when it runs: online, offline or both.'
      : wanted.on && chosenOnly && !wanted.servers.length && !wanted.clients.length ? 'Choose at least one server or client, or "Every client".' : '',
  );
  const serverName = (id) => page?.servers.find((s) => s.id === id)?.name ?? id;
  const fileName = $derived(name || newName);
  // Two nodes can have a server with the same name.
  const chipText = (s) => (page.servers.filter((x) => x.name === s.name).length > 1 ? `${s.name} (${nodeOf(s).name})` : s.name);

  function use(e) {
    const own = code.trim() && !examples.some((x) => x.code === code) && code !== base.content;
    if (own && !confirm('Replace your text with this example?')) return;
    code = e.code;
    if (!name) newName = freeName(e.name, taken);
    error = '';
  }

  function toggleServer(id) {
    rule.servers = rule.servers.includes(id) ? rule.servers.filter((x) => x !== id) : [...rule.servers, id].sort();
  }

  /** Save what changed; true when it worked. */
  async function save() {
    error = '';
    if (badName || problem) {
      error = badName || problem;
      return false;
    }
    busy = 'save';
    try {
      if (codeChanged) {
        const r = await api(scriptPath(node, fileName), { method: 'PUT', body: { content: code, version: base.version } });
        const s = r.scripts.find((x) => x.name === fileName);
        base = { content: s.content, version: s.version };
        code = s.content;
      }
      if (ruleChanged || !name) {
        const r = await api(`${scriptPath(node, fileName)}/rule`, { method: 'PUT', body: wanted });
        savedRule = JSON.stringify(r);
        rule = structuredClone(r);
      }
      await onchange?.();
      if (!name) {
        name = fileName;
        setQuery({ node: node || '-', name }); // ?new stays: the page keeps this editor
      }
      return true;
    } catch (e) {
      error = e.message;
      return false;
    } finally {
      busy = '';
    }
  }

  async function saveOnly() {
    if (await save()) toast('Saved.');
  }

  async function runTest() {
    if (changed && !(await save())) return;
    busy = 'test';
    result = null;
    const [server, client] = test.client ? [test.client.slice(0, test.client.indexOf('/')), test.client.slice(test.client.indexOf('/') + 1)] : ['', ''];
    try {
      result = await api(`${scriptPath(node, fileName)}/test`, { method: 'POST', body: { event: test.event, server, client } });
      await onchange?.();
    } catch (e) {
      result = { ok: false, error: e.message, output: '', millis: 0 };
    } finally {
      busy = '';
    }
  }

  async function doRemove() {
    busy = 'remove';
    try {
      await api(scriptPath(node, name), { method: 'DELETE' });
      await onchange?.();
      toast('Script deleted.');
      navigate('/scripts');
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = '';
      remove = false;
    }
  }

  function reload() {
    code = stored.content;
    base = { content: stored.content, version: stored.version };
    error = '';
  }
  const warn = (e) => changed && name && e.preventDefault();
</script>

<svelte:window onbeforeunload={warn} />

<header class="head">
  <div class="title">
    <a class="small" href="/scripts">← Scripts</a>
    {#if name}<h1 class="mono">{name}</h1>{:else}<h1>New script</h1>{/if}
    <p class="muted small">{#if name}On node {nodeOf(node).name}{/if}{#if changed && name}{' '}<span class="unsaved">· unsaved changes</span>{/if}</p>
  </div>
  <div class="do">
    {#if name && editable}<button class="btn danger" onclick={() => (remove = true)}>Delete</button>{/if}
    <button class="btn primary" disabled={!!busy || !changed} onclick={saveOnly}>{busy === 'save' ? 'Saving…' : 'Save'}</button>
  </div>
</header>

{#if name && !stored}
  <div class="banner warn">There is no script {name} on this node.</div>
{:else if !name && !on?.editable}
  <div class="banner warn">No node lets this web UI write scripts. Set <code>TD_SCRIPTS=on</code> in the node's <code>.env</code> and start it again.</div>
{:else}
  {#if error}<div class="banner bad gap" role="alert"><pre>{error}</pre></div>{/if}
  {#if stored?.problem && !error}<div class="banner bad gap"><pre>{stored.problem}</pre></div>{/if}
  {#if stored?.missing}<div class="banner bad gap">The file is not in <code>{on.dir}</code> any more. Switch the script off, or put the file back.</div>{/if}
  {#if elsewhere}<div class="banner warn gap">The file was changed meanwhile. <button class="btn small" onclick={reload}>Load the new version</button></div>{/if}

  <div class="columns">
    <div class="col">
      <section class="panel">
        <div class="panel-body body">
          {#if !name}
            <div class="new">
              <label class="field"><span>Name</span><input class="mono" bind:value={newName} spellcheck="false" autocomplete="off" aria-invalid={!!badName} /></label>
              {#if nodes.filter((n) => n.editable).length > 1}
                <label class="field"><span>Runs on node</span><select bind:value={node}>{#each nodes.filter((n) => n.editable) as n (n.node)}<option value={n.node}>{nodeOf(n.node).name}</option>{/each}</select></label>
              {/if}
            </div>
            {#if badName}<p class="small badname">{badName}</p>{/if}
          {/if}
          {#if !name}
            <div class="examples" role="group" aria-label="Examples">
              {#each examples as e (e.id)}<button type="button" class={{ ex: true, now: code === e.code }} onclick={() => use(e)}><strong>{e.title}</strong><small>{e.text}</small></button>{/each}
            </div>
          {:else if !editable && !stored?.missing}
            <p class="small muted">Read-only here: edit <code>{on.dir}/{name}</code> on the node, or set <code>TD_SCRIPTS=on</code> in its <code>.env</code>.</p>
          {/if}
          <ShellEditor bind:this={editor} bind:value={code} readonly={!editable} badLine={errorLine(error || (codeChanged ? '' : stored?.problem))} label={`Code of ${fileName}`} />
          <p class="hint">
            bash, {on?.user ? `as the user ${on.user} without root rights` : "with the agent's rights"}, 30 seconds at most. <code>curl</code> is there. What it prints is kept with the run.
          </p>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><h2>Test</h2></div>
        <div class="panel-body body">
          <div class="test">
            <label class="field"><span>Event</span><select bind:value={test.event}><option value="online">online</option><option value="offline">offline</option></select></label>
            <label class="field grow"><span>Client</span>
              <select bind:value={test.client}>
                <option value="">Example: my-phone</option>
                {#each unique as c (keyOf(c))}<option value={keyOf(c)}>{labelOf(c)} · {serverName(c.server)}</option>{/each}
              </select>
            </label>
            <button class="btn" disabled={!!busy || (!!stored?.problem && !codeChanged)} onclick={runTest}>{busy === 'test' ? 'Running…' : changed ? '▶ Save and test' : '▶ Test'}</button>
          </div>
          <p class="hint">It really runs, also while it is switched off. <code>$TD_TEST</code> is then 1.</p>
          {#if result}
            <div class="console" role="status">
              <div class={['verdict', result.ok ? 'good' : 'wrong']}>{result.ok ? '✓ Finished' : `✗ ${result.error || 'Failed'}`}<span>{result.millis} ms</span></div>
              <pre>{result.output || '(no output)'}</pre>
              {#if result.truncated}<p class="small">The output was longer.</p>{/if}
            </div>
          {/if}
        </div>
      </section>

      {#if name}
        <section class="panel">
          <div class="panel-head"><h2>Last runs</h2></div>
          <div class="panel-body"><ScriptRuns runs={stored?.runs ?? []} /></div>
        </section>
      {/if}
    </div>

    <div class="col">
      <section class="panel">
        <div class="panel-head"><h2>When it runs</h2><Switch bind:on={rule.on} label="Run this script" /></div>
        <div class="panel-body body">
          <div class="events">
            <label class={{ event: true, yes: rule.online }}><input type="checkbox" bind:checked={rule.online} />🟢 Client goes online</label>
            <label class={{ event: true, yes: rule.offline }}><input type="checkbox" bind:checked={rule.offline} />🔴 Client goes offline</label>
          </div>
          <div class="who" role="radiogroup" aria-label="For whom">
            <label class="check"><input type="radio" name="who" checked={!chosenOnly} onchange={() => (chosenOnly = false)} /> Every client</label>
            <label class="check"><input type="radio" name="who" checked={chosenOnly} onchange={() => (chosenOnly = true)} /> Only the ones I choose</label>
          </div>
          {#if chosenOnly}
            {#if page}
              <div class="servers" role="group" aria-label="All clients of a server">
                <span class="small muted">All clients of</span>
                {#each page.servers as s (s.id)}<button type="button" class={{ chip: true, yes: rule.servers.includes(s.id) }} aria-pressed={rule.servers.includes(s.id)} onclick={() => toggleServer(s.id)}>{chipText(s)}</button>{/each}
              </div>
              <div class="picker"><ConnectionPicker list={unique} servers={page.servers} bind:chosen={picked} /></div>
            {:else}<p class="muted small">Loading the clients…</p>{/if}
          {/if}
          {#if problem}<p class="small badname">{problem}</p>{:else}<p class="small muted">{rule.on ? 'Runs' : 'Would run'} for {scopeText(wanted, serverName, (k) => labels.get(k) ?? k.slice(k.indexOf('/') + 1))}.</p>{/if}
          <p class="hint">A quick reconnect does not count: "offline" comes after the minutes set under <a href="/notifications">Notifications</a> (Client online / offline).</p>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><h2>Variables</h2>{#if editable}<span class="faint small">click to insert</span>{/if}</div>
        <div class="panel-body body">
          <p class="small muted">The script knows who and what. Use them in conditions, in double quotes:</p>
          <pre class="sample"><span class="w">if</span> [ "<b>$TD_CLIENT</b>" = "my-phone" ] &&
   [ "<b>$TD_EVENT</b>" = "online" ]; <span class="w">then</span>
  echo "hello"
<span class="w">fi</span></pre>
          <ul class="vars">
            {#each variables as [v, what, example, when] (v)}
              <li>
                <button type="button" class="var mono" disabled={!editable} onclick={() => editor.insert('$' + v)} title={editable ? `Insert $${v}` : undefined}>${v}</button>
                {#if when}<span class="tag">{when} only</span>{/if}
                <small>{what}. <span class="mono faint">{example}</span></small>
              </li>
            {/each}
          </ul>
        </div>
      </section>

    </div>
  </div>
{/if}

<Dialog bind:open={remove} title={`Delete ${name}?`}>
  <p>The file is deleted from the node, with its rule and the list of its runs.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (remove = false)}>Keep</button>
    <button class="btn danger solid" disabled={busy === 'remove'} onclick={doRemove}>Delete</button>
  {/snippet}
</Dialog>

<style>
  .head { display: flex; align-items: flex-end; justify-content: space-between; gap: var(--space-4); margin-bottom: var(--space-4); }
  .title { min-width: 0; }
  h1 { overflow-wrap: anywhere; }
  h1.mono { font-size: 1.35rem; margin: 2px 0; }
  code { overflow-wrap: anywhere; }
  .do { display: flex; gap: var(--space-2); flex: none; }
  .unsaved { color: var(--warn); }
  .gap { margin-bottom: var(--space-3); }
  .banner pre { margin: 0; font: inherit; white-space: pre-wrap; overflow-wrap: anywhere; }
  .body { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-3); }
  .panel-head { align-items: center; }
  .new { display: flex; flex-wrap: wrap; gap: var(--space-3); }
  .new .field:first-child { flex: 1 1 220px; }
  .badname { color: var(--bad); }
  .examples { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: var(--space-2); }
  .ex { display: grid; align-content: start; gap: 2px; padding: var(--space-2) var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-m); background: none; color: var(--ink); font: inherit; text-align: left; cursor: pointer; }
  .ex:hover { border-color: var(--accent); }
  .ex.now { border-color: var(--accent); background: var(--accent-soft); }
  .ex strong { font-size: var(--step--1); font-weight: 600; }
  .ex small { color: var(--ink-2); font-size: 12px; line-height: 1.35; }
  .test { display: flex; flex-wrap: wrap; align-items: flex-end; gap: var(--space-3); }
  .grow { flex: 1 1 180px; }
  .test .btn { height: 36px; }
  .console { border-radius: var(--radius-m); overflow: hidden; background: #10181b; color: #dbe7e6; }
  .console pre { margin: 0; padding: var(--space-3) var(--space-4); max-height: 320px; overflow: auto; font-family: var(--mono); font-size: 13px; white-space: pre-wrap; overflow-wrap: anywhere; }
  .console p { padding: 0 var(--space-4) var(--space-3); }
  .verdict { display: flex; justify-content: space-between; gap: var(--space-3); padding: var(--space-2) var(--space-4); background: #1c282c; font-size: var(--step--1); font-weight: 600; }
  .verdict span { color: #8fa3a7; font-weight: 400; }
  .good { color: #5cc285; }
  .wrong { color: #f08079; }
  .events { display: grid; gap: var(--space-2); }
  .event { display: flex; align-items: center; gap: var(--space-2); padding: var(--space-2) var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-m); cursor: pointer; }
  .event.yes { border-color: var(--accent); background: var(--accent-soft); }
  .event input, .check input { height: auto; }
  .who { display: flex; flex-wrap: wrap; gap: var(--space-2) var(--space-4); }
  .servers { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); }
  .chip { padding: 2px 10px; border: 1px solid var(--line); border-radius: 999px; background: none; color: var(--ink); font: inherit; font-size: var(--step--1); cursor: pointer; }
  .chip.yes { border-color: var(--accent); background: var(--accent); color: var(--accent-ink); }
  .picker :global(ul) { max-height: 260px; }
  .sample { margin: 0; padding: var(--space-2) var(--space-3); overflow-x: auto; border-radius: var(--radius-s); background: var(--sunken); font-family: var(--mono); font-size: 12px; line-height: 1.6; }
  .sample b { color: var(--accent); font-weight: 400; }
  .sample .w { color: var(--warn); }
  .vars { display: grid; gap: var(--space-2); max-height: 340px; margin: 0; padding: 0; overflow-y: auto; list-style: none; }
  .vars small { display: block; color: var(--ink-2); font-size: var(--step--1); overflow-wrap: anywhere; }
  .var { padding: 1px 6px; border: 0; border-radius: var(--radius-s); background: var(--accent-soft); color: var(--accent); font-size: 12.5px; cursor: pointer; }
  .var:hover:not(:disabled) { background: var(--accent); color: var(--accent-ink); }
  .var:disabled { cursor: default; }
  .tag { padding: 0 6px; border-radius: 999px; background: var(--sunken); color: var(--ink-2); font-size: 12px; }
  @media (max-width: 1200px) { .examples { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
  @media (max-width: 640px) {
    .head { flex-direction: column; align-items: stretch; }
    .test > * { flex: 1 1 100%; }
    .test .btn { justify-content: center; }
  }
</style>

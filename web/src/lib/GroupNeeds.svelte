<script>
  // What an admin has to do on a node before a server there can follow a main
  // server that uses files of their own: put the files there, and allow it.
  // Nothing is shown for an ordinary group.
  import { needsView } from './group.js';
  import { toast } from './state.svelte.js';

  // needs: GET /groups/{id}/needs; node: its name; oncheck: ask again.
  let { needs, node, checking = false, oncheck } = $props();
  const v = $derived(needsView(needs));
  const line = 'TD_GROUP_CUSTOM_CONFIG=on';
  async function copy() {
    try {
      await navigator.clipboard.writeText(line);
      toast('Copied.');
    } catch {
      toast('Select the text and copy it.', 'bad');
    }
  }
</script>

{#snippet mark(done, n)}
  <span class="mark" class:done aria-hidden="true">
    {#if done}<svg viewBox="0 0 16 16" width="14" height="14"><path d="M3 8.5l3.2 3.2L13 4.8" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" /></svg>{:else}{n}{/if}
  </span>
{/snippet}

{#if v}
  <section class="needs" class:ready={v.ready} aria-live="polite">
    {#if v.problem}
      <h3>This server cannot be copied to another node yet</h3>
      <p>{v.problem}.</p>
    {:else if v.outdated}
      <h3>Update trapdoor on {node} first</h3>
      <p>The main server uses files of your own. {node} runs an older version, which cannot say what is missing there.</p>
    {:else if v.ready}
      <div class="top">{@render mark(true)}<h3>{node} has all your files</h3></div>
      <ul class="have">{#each v.files as f (f.path)}<li class="mono">{f.path}</li>{/each}</ul>
    {:else}
      <h3>{v.filesDone || v.allowed ? `One thing is left on ${node}` : `${node} needs two things from you`}</h3>
      <p>
        {v.outsideCA && v.custom ? 'The main server trusts your own CA and runs scripts or plugins of yours.' : v.outsideCA ? 'The main server trusts your own CA.' : v.custom ? 'The main server runs scripts or plugins of yours.' : 'The settings of the main server name files of yours.'}
        trapdoor copies the settings, but it never sends these files.
      </p>
      <ol>
        <li>
          {@render mark(v.filesDone, 1)}
          <div>
            <strong>{v.filesDone ? 'Your files are there' : `Put your files on ${node}`}</strong>
            {#if !v.filesDone}<p>Same path and same content as on the main server.{#if v.inFolder}{' '}{#if v.relative}Paths without a <code>/</code> at the start are in <code>/etc/openvpn</code>, {:else}<code>/etc/openvpn</code> is{/if}{' '}the folder <code>openvpn</code> next to the node's <code>docker-compose.yml</code>.{/if}</p>{/if}
            <ul class="files">
              {#each v.files as f (f.path)}
                <li>
                  <span class="file"><span class="mono">{f.path}</span><small>{f.uses.join(' · ')}</small>{#if f.problem && !f.missing}<small class="why">{f.problem}</small>{/if}</span>
                  <span class="pill {f.problem ? 'warn' : 'ok'}">{f.missing ? 'Missing' : f.problem ? 'To fix' : 'Found'}</span>
                </li>
              {/each}
            </ul>
            {#each v.other as o (o)}<p class="why">{o}</p>{/each}
          </div>
        </li>
        <li>
          {@render mark(v.allowed, 2)}
          <div>
            <strong>{v.allowed ? `${node} allows it` : `Allow it on ${node}`}</strong>
            {#if !v.allowed}
              <p>Add this line to the node's <code>.env</code>, then run <code>docker compose up -d</code> there.</p>
              <div class="cmd"><code class="mono">{line}</code><button type="button" class="btn small" onclick={copy}>Copy</button></div>
              <p class="faint">From then on the main server decides what OpenVPN runs and trusts on {node}, so this can only be turned on at the machine itself.</p>
            {/if}
          </div>
        </li>
      </ol>
    {/if}
    {#if v.outsideCA && !v.problem && !v.outdated}
      <p class="note"><strong>Blocking a client:</strong> do it in your CA, then put its new list on every node. Blocking in trapdoor has no effect on these clients.</p>
    {/if}
    {#if !v.ready}<div class="foot"><button type="button" class="btn small" disabled={checking} onclick={oncheck}>{checking ? 'Checking…' : 'Check again'}</button></div>{/if}
  </section>
{/if}

<style>
  .needs { display: grid; gap: var(--space-3); min-width: 0; padding: var(--space-4); border: 1px solid var(--accent); border-radius: 10px; background: color-mix(in srgb, var(--accent-soft) 35%, var(--surface)); font-size: var(--step--1); }
  .needs.ready { border-color: var(--ok); background: color-mix(in srgb, var(--ok-soft) 45%, var(--surface)); }
  h3 { margin: 0; font-size: var(--step-0); }
  p { margin: 0; color: var(--ink-2); }
  .top { display: flex; align-items: center; gap: var(--space-3); }
  ol, ul { margin: 0; padding: 0; list-style: none; }
  ol { display: grid; gap: var(--space-4); }
  ol > li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--space-3); }
  ol > li > div { display: grid; gap: var(--space-2); min-width: 0; }
  ol strong { line-height: 24px; }
  .mark { display: grid; place-items: center; width: 24px; height: 24px; border-radius: 50%; background: var(--accent); color: var(--accent-ink); font-weight: 600; }
  .mark.done { background: var(--ok); color: var(--surface); }
  .files { border: 1px solid var(--line); border-radius: var(--radius-m); background: var(--surface); }
  .files li { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); padding: var(--space-2) var(--space-3); }
  .files li + li { border-top: 1px solid var(--line); }
  .files .pill { flex: none; }
  .file { display: grid; min-width: 0; overflow-wrap: anywhere; }
  small { color: var(--ink-3); font-size: 12px; }
  .why { color: var(--warn); }
  .have { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-4); padding-left: 36px; color: var(--ink-2); overflow-wrap: anywhere; }
  .cmd { display: flex; align-items: center; gap: var(--space-2); }
  .cmd code { flex: 1; min-width: 0; overflow-x: auto; white-space: pre; padding: 6px 10px; border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--surface); }
  .note { padding-top: var(--space-3); border-top: 1px solid var(--line); }
  .note strong { color: var(--ink); }
</style>

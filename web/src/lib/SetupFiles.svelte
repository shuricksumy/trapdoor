<script>
  // Files to put on a machine (docker-compose.yml, .env) and the commands to
  // run there, as tabs with Copy and Download. files: [{ name, text }];
  // steps: [[what, command]], a null "what" adds the command to the step before.
  import { toast } from './state.svelte.js';

  let { files = [], steps = [] } = $props();
  let current = $state('docker-compose.yml');
  const names = $derived([...files.map((f) => f.name), 'Next steps']);
  const shown = $derived(names.includes(current) ? current : names[0]);
  const file = $derived(files.find((f) => f.name === shown));
  const grouped = $derived(
    steps.reduce((out, [what, cmd]) => {
      if (what === null && out.length) out[out.length - 1].cmds.push(cmd);
      else out.push({ what, cmds: cmd ? [cmd] : [] });
      return out;
    }, []),
  );

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast('Copied.');
    } catch {
      toast('Select the text and copy it.', 'bad');
    }
  }

  function download(f) {
    const url = URL.createObjectURL(new Blob([f.text], { type: 'text/plain' }));
    const a = Object.assign(document.createElement('a'), { href: url, download: f.name });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
</script>

<div class="files">
  <div class="tabs" role="tablist" aria-label="Files">
    {#each names as n (n)}
      <button type="button" role="tab" aria-selected={n === shown} class={{ on: n === shown }} onclick={() => (current = n)}>{n}</button>
    {/each}
  </div>
  {#if file}
    <div class="bar">
      <span class="mono name">{file.name}</span>
      {#if file.name === '.env'}<span class="faint small">Holds secrets. Some browsers save it as “env”: rename it to .env.</span>{/if}
      <span class="grow"></span>
      <button type="button" class="btn small" onclick={() => copy(file.text)}>Copy</button>
      <button type="button" class="btn small" onclick={() => download(file)}>Download</button>
    </div>
    <pre class="mono small code">{file.text}</pre>
  {:else}
    <ol class="steps">
      {#each grouped as s, i (i)}
        <li>
          <p>{s.what}</p>
          {#each s.cmds as c (c)}
            <div class="cmd"><code class="mono small">{c}</code><button type="button" class="btn small" onclick={() => copy(c)}>Copy</button></div>
          {/each}
        </li>
      {/each}
    </ol>
  {/if}
</div>

<style>
  .files { min-width: 0; max-width: 100%; border: 1px solid var(--line); border-radius: 8px; overflow: hidden; background: var(--surface); }
  .tabs { display: flex; gap: 2px; flex-wrap: wrap; padding: var(--space-2); border-bottom: 1px solid var(--line); }
  .tabs button { background: none; border: 0; padding: 6px 12px; border-radius: var(--radius-s); color: var(--ink-2); font: inherit; font-weight: 500; cursor: pointer; }
  .tabs button:hover { background: var(--sunken); color: var(--ink); }
  .tabs button.on { background: var(--accent-soft); color: var(--accent); }
  .bar { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; padding: var(--space-2) var(--space-3); }
  .name { font-weight: 600; }
  .grow { flex: 1; }
  .code { margin: 0; padding: var(--space-3); max-height: 420px; overflow: auto; white-space: pre; background: var(--sunken); border-top: 1px solid var(--line); }
  .steps { margin: 0; padding: var(--space-3) var(--space-4) var(--space-2) var(--space-6, 40px); }
  .steps li { margin-bottom: var(--space-3); }
  .steps p { margin: 0 0 var(--space-1); }
  .cmd { display: flex; align-items: center; gap: var(--space-2); margin-bottom: var(--space-1); }
  .cmd code { flex: 1; min-width: 0; overflow-x: auto; white-space: pre; padding: 6px 10px; border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--sunken); }
</style>

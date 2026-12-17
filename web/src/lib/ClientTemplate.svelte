<script>
  import Fold from './Fold.svelte';
  import Dialog from './Dialog.svelte';
  import { onMount } from 'svelte';
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { dateTime } from './format.js';
  import { lineDiff } from './diff.js';
  import { templateRemotes } from './clientTemplate.js';

  // client-template.txt: the start of every .ovpn profile (where clients
  // connect, proto, client options). trapdoor adds the certificates and keys.
  // Read at every download: no OpenVPN restart, but devices need their
  // profile again.
  let t = $state(null); // as loaded
  let raw = $state(''); // being edited
  let loadError = $state('');
  let tab = $state('edit');
  let preview = $state(null); // { raw, problems, diff }
  let busy = $state(false);
  let saveError = $state('');

  async function load() {
    try {
      t = await api('/client-template');
      raw = t.raw;
      loadError = '';
    } catch (e) {
      loadError = e.message;
    }
  }
  onMount(load);

  const dirty = $derived(!!t && raw !== t.raw);
  const remotes = $derived(templateRemotes(t?.raw));
  const summary = $derived(t ? (remotes.length ? remotes.join(' · ') : t.raw ? 'no remote line' : 'not created yet') : '');

  async function check() {
    busy = true;
    saveError = '';
    try {
      const r = await api('/client-template/check', { method: 'POST', body: { raw } });
      preview = { ...r, diff: lineDiff(t.raw, r.raw) };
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
      t = await api('/client-template', { method: 'PUT', body: { raw: preview.raw, base_version: t.version } });
      raw = t.raw;
      preview = null;
      toast('Client profile template saved. Profiles downloaded from now on use it.');
    } catch (e) {
      saveError = e.status === 409 ? 'The template was changed by someone else. Reload to see the current file.' : e.message;
    } finally {
      busy = false;
    }
  }

  // Backups
  let backups = $state([]);
  let viewing = $state({ open: false, name: '', raw: '' });
  $effect(() => {
    if (tab !== 'backups') return;
    api('/client-template/backups').then((b) => (backups = b)).catch((e) => toast(e.message, 'bad'));
  });
  async function view(b) {
    try {
      const r = await api(`/client-template/backups/${encodeURIComponent(b.name)}`);
      viewing = { open: true, name: b.name, raw: r.raw };
    } catch (e) {
      toast(e.message, 'bad');
    }
  }
  function useBackup() {
    raw = viewing.raw;
    viewing.open = false;
    tab = 'edit';
    toast('Backup loaded into the editor. Review and save it to restore.');
  }
</script>

<Fold id="ovpn-client-template" title="Client profile template" {summary}>
  {#snippet badge()}{#if t?.problems?.some((p) => p.error)}<span class="pill bad">problem</span>{/if}{/snippet}
  <div class="cfg">
    <p class="muted intro">
      The start of every downloaded <code>.ovpn</code> profile: the <code>remote</code> address and port clients connect to, the protocol, and client options.
      trapdoor adds the certificates and keys. Saving needs no OpenVPN restart, but devices only get the change when they download their profile again.
    </p>

    {#if loadError}<div class="banner bad" role="alert">Could not load client-template.txt: {loadError}</div>{/if}

    {#if t && t.problems.length}
      <ul class="problems">
        {#each t.problems as p (p.message)}
          <li><span class="pill {p.error ? 'bad' : 'warn'}">{p.error ? 'Error' : 'Note'}</span> {p.message}</li>
        {/each}
      </ul>
    {/if}

    <div class="tabs" role="tablist">
      {#each [['edit', 'client-template.txt'], ['backups', 'Backups']] as [key, label] (key)}
        <button role="tab" aria-selected={tab === key} onclick={() => (tab = key)}>{label}</button>
      {/each}
    </div>

    {#if t && tab === 'edit'}
      <div class="panel rawbox">
        <textarea bind:value={raw} spellcheck="false" aria-label="client-template.txt" rows="16" placeholder={'client\ndev tun\nproto udp\nremote vpn.example.com 1194\n…'}></textarea>
        {#if saveError && !preview}<div class="banner bad" role="alert">{saveError}</div>{/if}
        <div class="actions">
          <button class="btn" disabled={!dirty || busy} onclick={() => (raw = t.raw)}>Discard</button>
          <button class="btn primary" disabled={!dirty || busy} onclick={check}>{busy ? 'Checking…' : 'Review changes'}</button>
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

<Dialog bind:open={() => preview !== null, (v) => !v && (preview = null)} title="Review changes to client-template.txt">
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
    <p class="hint">Profiles already on devices keep the old settings: download or send them again.</p>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (preview = null)}>Back</button>
    <button class="btn primary" disabled={busy || !preview || preview.diff.length === 0 || preview.problems.some((p) => p.error)} onclick={save}>{busy ? 'Saving…' : 'Save'}</button>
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
  .cfg { padding: var(--space-4) var(--space-5) var(--space-5); }
  .intro { margin: 0 0 var(--space-3); font-size: var(--step--1); }
  .banner { margin-bottom: var(--space-3); }
  .problems { list-style: none; margin: 0 0 var(--space-3); padding: 0; display: grid; gap: 6px; font-size: var(--step--1); }
  .problems li { display: flex; gap: var(--space-2); align-items: baseline; }
  .problems.in-dialog { margin: 0; }
  .tabs { display: flex; gap: 2px; margin-bottom: var(--space-3); }
  .tabs button { height: 32px; padding: 0 var(--space-3); border: 0; border-radius: var(--radius-s); background: transparent; color: var(--ink-2); font: inherit; font-weight: 500; cursor: pointer; }
  .tabs button:hover { background: var(--sunken); color: var(--ink); }
  .tabs button[aria-selected='true'] { background: var(--surface); color: var(--ink); box-shadow: inset 0 0 0 1px var(--line); }
  .rawbox { display: grid; }
  textarea {
    width: 100%;
    min-height: 280px;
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
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); padding: var(--space-4) var(--space-5); }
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
  td.act { text-align: right; }
  code { font-family: var(--mono); font-size: 12px; }
</style>

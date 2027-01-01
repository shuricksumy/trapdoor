<script>
  // This web UI's own key: what nodes check before they send anything.
  import { api } from './api.js';
  import { readOnly, toast } from './state.svelte.js';
  import { fingerprintGroups, keyPicture, keySummary } from './webKey.js';
  import Dialog from './Dialog.svelte';

  let { key, nodes, error = '', onchange } = $props();
  const sum = $derived(keySummary(key, nodes));
  const pic = $derived(keyPicture(key?.fingerprint));
  const date = (iso) => new Date(iso).toLocaleDateString([], { dateStyle: 'medium' });
  let ask = $state({ open: false, what: '', busy: false });
  const notNew = $derived(sum.count.previous + sum.count.away + sum.count.other);

  async function copy() {
    try {
      await navigator.clipboard.writeText(key.fingerprint);
      toast('Copied.');
    } catch {
      toast('Select the text and copy it.', 'bad');
    }
  }

  async function run() {
    ask.busy = true;
    try {
      if (ask.what === 'replace') {
        const k = await api('/nodes/key/replace', { method: 'POST' });
        const failed = Object.keys(k.failed ?? {});
        toast(failed.length ? `New key made. Not there yet: ${failed.join(', ')}.` : 'New key made, and every node that checks it has it.', failed.length ? 'bad' : undefined);
      } else {
        await api('/nodes/key/previous', { method: 'DELETE' });
        toast('The old key is not accepted any more.');
      }
      ask.open = false;
      onchange?.();
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      ask.busy = false;
    }
  }
</script>

<section class="panel" aria-labelledby="webkey-title">
  <div class="panel-head">
    <h2 id="webkey-title">This web UI's key</h2>
    {#if key && !readOnly() && !key.previous}
      <button class="btn small" onclick={() => (ask = { open: true, what: 'replace', busy: false })}>Replace the key</button>
    {/if}
  </div>
  <div class="panel-body body">
    {#if error}
      <div class="banner bad" role="alert">Could not load the key: {error}</div>
    {:else if !key}
      <p class="muted">Loading…</p>
    {:else}
      <div class="state {sum.level}">
        <svg viewBox="0 0 24 24" width="28" height="28" aria-hidden="true">
          <path d="M12 2.5 4.5 5.5v6c0 4.6 3.1 8.4 7.5 10 4.4-1.6 7.5-5.4 7.5-10v-6z" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" />
          {#if sum.level === 'warn'}<path d="M12 8v5M12 16v.2" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
          {:else}<path d="m8.5 12 2.5 2.5 4.5-5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />{/if}
        </svg>
        <div><strong>{sum.title}</strong><span class="small">{sum.text}</span></div>
      </div>
      <p class="muted small">
        A node compares this key before it sends its token. A false certificate, or a service that opens the HTTPS in between, gets
        nothing. No certificate company is involved.
      </p>
      <div class="key">
        <svg class="pic" viewBox="-0.5 -0.5 8 8" role="img" aria-label="Picture of this key: another key looks different">
          {#each pic.cells as [x, y] (`${x}-${y}`)}<rect {x} {y} width="1.02" height="1.02" fill="hsl({pic.hue} 55% 48%)" />{/each}
        </svg>
        <dl>
          <dt>Fingerprint</dt>
          <dd><span class="mono fp" aria-label={key.fingerprint}>{#each fingerprintGroups(key.fingerprint) as g, i (i)}<span>{g}</span>{/each}</span> <button class="btn small" onclick={copy}>Copy</button></dd>
          <dt>Made on</dt>
          <dd>{date(key.created_at)}</dd>
          <dt>Expires</dt>
          <dd>Never <span class="faint small">nodes compare the key itself, not a date</span></dd>
        </dl>
      </div>
      {#if key.previous}
        <div class="old">
          <div>
            <strong>The old key still works</strong>
            <span class="small muted">From {date(key.previous.created_at)}, <span class="mono">{fingerprintGroups(key.previous.fingerprint).slice(0, 2).join(' ')}…</span> Nodes that were away get the new key when they connect. End the old one when all of them have it.</span>
          </div>
          {#if !readOnly()}<button class="btn small" class:danger={notNew > 0} onclick={() => (ask = { open: true, what: 'end', busy: false })}>End the old key</button>{/if}
        </div>
      {/if}
    {/if}
  </div>
</section>

<Dialog bind:open={ask.open} title={ask.what === 'replace' ? 'Replace the key?' : 'End the old key?'}>
  {#if ask.what === 'replace'}
    <p>Useful when someone may have had this web UI's database or an unencrypted backup. Otherwise there is no need to.</p>
    <p>Connected nodes get the new key by themselves, without a break. The old one works until you end it, so nodes that are away now are not locked out.</p>
    <p class="muted small">Files from “Add a node” that were not used yet have the old key: make them again.</p>
  {:else if notNew > 0}
    <p><strong>{notNew} {notNew === 1 ? 'node does' : 'nodes do'} not have the new key yet, or {notNew === 1 ? 'is' : 'are'} not connected.</strong> Without the old key they cannot connect until you put the new fingerprint into their <code>.env</code> as <code>TD_JOIN_FINGERPRINT</code>.</p>
  {:else}
    <p>Every connected node has the new key. The old one will not be accepted any more.</p>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (ask.open = false)}>Cancel</button>
    <button class="btn {ask.what === 'end' && notNew > 0 ? 'danger solid' : 'primary'}" disabled={ask.busy} onclick={run}>{ask.busy ? 'Working…' : ask.what === 'replace' ? 'Make a new key' : 'End the old key'}</button>
  {/snippet}
</Dialog>

<style>
  .panel { margin-bottom: var(--space-5); }
  .panel-head { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); }
  .body { display: grid; gap: var(--space-4); }
  .body p { margin: 0; max-width: 760px; }
  .state { display: flex; align-items: center; gap: var(--space-3); padding: var(--space-3) var(--space-4); border-radius: 10px; background: var(--sunken); color: var(--ink-2); }
  .state.ok { background: var(--ok-soft); color: var(--ok); }
  .state.warn { background: var(--warn-soft); color: var(--warn); }
  .state svg { flex: none; }
  .state div { display: grid; min-width: 0; }
  .state .small { color: var(--ink-2); }
  .key { display: flex; gap: var(--space-5); align-items: flex-start; }
  .pic { flex: none; width: 92px; height: 92px; border: 1px solid var(--line); border-radius: 10px; background: var(--surface); }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: var(--space-2) var(--space-4); margin: 0; align-items: baseline; min-width: 0; }
  dt { color: var(--ink-3); }
  dd { margin: 0; min-width: 0; }
  .fp { display: inline-flex; flex-wrap: wrap; gap: 0 0.6ch; margin-right: var(--space-2); }
  .old { display: flex; justify-content: space-between; align-items: center; gap: var(--space-4); border-top: 1px solid var(--line); padding-top: var(--space-4); }
  .old div { display: grid; gap: 2px; min-width: 0; }
  .old .btn { flex: none; }
  .btn.danger:not(.solid) { color: var(--bad); }
  @media (max-width: 600px) {
    .key { gap: var(--space-3); }
    .pic { width: 64px; height: 64px; }
    dl { grid-template-columns: 1fr; gap: 0; }
    dd { margin-bottom: var(--space-2); }
    .old { flex-direction: column; align-items: stretch; }
  }
</style>

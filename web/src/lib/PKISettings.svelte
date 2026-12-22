<script>
  import Fold from './Fold.svelte';
  import PKIFields from './PKIFields.svelte';
  import { onMount } from 'svelte';
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { body, summary } from './pkiSettings.js';

  // Certificate settings of this OpenVPN server's PKI, kept in easyrsa's
  // format in <pki>/vars: the native PKI reads them for every new
  // certificate and CRL, and so does easyrsa on the same directory.
  let info = $state(null); // as loaded
  let s = $state(null); // being edited
  let loadError = $state('');
  let busy = $state(false);
  let saveError = $state('');
  let problems = $state([]);

  function take(i) {
    info = i;
    s = { ...i.settings };
  }
  async function load() {
    try {
      take(await api('/pki/settings'));
      loadError = '';
    } catch (e) {
      loadError = e.status === 404 ? 'This node’s agent is too old for certificate settings; update it.' : e.message;
    }
  }
  onMount(load);

  const dirty = $derived(!!info && JSON.stringify(body(s)) !== JSON.stringify(body(info.settings)));
  const caEnd = $derived(info?.ca_not_after ? new Date(info.ca_not_after) : null);

  async function save(e) {
    e.preventDefault();
    busy = true;
    saveError = '';
    try {
      take(await api('/pki/settings', { method: 'PUT', body: body(s) }));
      toast('Certificate settings saved. New certificates and the CRL use them.');
    } catch (e) {
      saveError = e.message;
    } finally {
      busy = false;
    }
  }
</script>

<Fold id="pki-settings" title="Certificate settings" summary={summary(info?.settings)}>
  <div class="cfg">
  {#if loadError}
    <div class="banner bad" role="alert">{loadError}</div>
  {:else if info && !info.has_ca}
    <p class="muted">There is no certificate authority yet: set the server up first.</p>
  {:else if s}
    <form onsubmit={save}>
      <p class="muted intro">
        Lifetimes and names for certificates issued from now on. Existing certificates keep theirs. Kept in
        <span class="mono">{info.file}</span> in easyrsa’s format{info.exists ? '' : ' (created when you save)'}, so easyrsa on the same folder makes the same certificates.
      </p>
      <PKIFields bind:s {caEnd} inFile={info.in_file} saved={info.settings} bind:problems />
      {#if info.problems.length}
        <div class="banner warn">
          <strong>Lines in the vars file that are not used:</strong>
          <ul>{#each info.problems as p (p)}<li class="mono">{p}</li>{/each}</ul>
        </div>
      {/if}
      {#if info.unused.length}
        <p class="hint">Also in the vars file, used by easyrsa only: <span class="mono">{info.unused.join(', ')}</span>.</p>
      {/if}
      {#if saveError}<div class="banner bad" role="alert">{saveError}</div>{/if}
      <div class="actions">
        <button class="btn primary" type="submit" disabled={!dirty || busy || problems.length > 0}>{busy ? 'Saving…' : 'Save'}</button>
        {#if dirty}<button class="btn ghost" type="button" onclick={() => (s = { ...info.settings })}>Undo changes</button>{/if}
      </div>
    </form>
  {/if}
  </div>
</Fold>

<style>
  .cfg { padding: var(--space-4) var(--space-5) var(--space-5); }
  .intro { margin: 0 0 var(--space-4); max-width: 75ch; }
  .banner ul { margin: var(--space-1) 0 0; padding-left: var(--space-4); }
  .banner { margin: var(--space-3) 0; }
  .actions { display: flex; gap: var(--space-2); margin-top: var(--space-4); }
</style>

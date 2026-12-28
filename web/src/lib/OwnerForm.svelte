<script>
  // Add or change a person or place. clients: given to a new one right away.
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { assign } from './ownerActions.js';
  import Dialog from './Dialog.svelte';

  let { onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let open = $state(false);
  let owner = $state(null); // null: a new one
  let clients = $state([]);
  let form = $state({ kind: 'person', name: '', email: '', note: '' });
  let busy = $state(false);
  let error = $state('');

  export function create(kind = 'person', preset = {}, give = []) {
    owner = null;
    clients = give;
    form = { kind, name: '', email: '', note: '', ...preset };
    error = '';
    open = true;
  }
  export function edit(o) {
    owner = o;
    clients = [];
    form = { kind: o.kind, name: o.name, email: o.email, note: o.note };
    error = '';
    open = true;
  }

  async function save(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const o = await api(owner ? `/owners/${owner.id}` : '/owners', { method: owner ? 'PUT' : 'POST', body: form });
      if (clients.length) await assign({ type: 'owner', ...o }, clients);
      else toast(owner ? 'Saved.' : `Added ${o.name}.`);
      open = false;
      onsaved(o, !owner);
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
  const place = $derived(form.kind === 'place');
</script>

<Dialog bind:open title={owner ? `Edit ${owner.name}` : 'Add a person or place'}>
  <form id={formId} class="form" onsubmit={save}>
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
    <div class="kinds" role="radiogroup" aria-label="Person or place">
      <label class:on={!place}><input type="radio" bind:group={form.kind} value="person" /><span><strong>Person</strong><small>Moves around with a phone or laptop. Being offline is normal.</small></span></label>
      <label class:on={place}><input type="radio" bind:group={form.kind} value="place" /><span><strong>Place</strong><small>A home or office with devices that stay there. It should be online.</small></span></label>
    </div>
    <label class="field">
      <span>Name</span>
      <input bind:value={form.name} maxlength="64" required autocomplete="off" placeholder={place ? 'e.g. Cabin' : 'e.g. Anna'} />
    </label>
    <label class="field">
      <span>{place ? "Contact's email (optional)" : 'Email (optional)'}</span>
      <input type="email" bind:value={form.email} autocomplete="off" placeholder="name@example.com" />
      <span class="hint">{place ? 'Who looks after this place. Its profiles are sent there.' : 'To send the profiles to.'}</span>
    </label>
    <label class="field">
      <span>Note (optional)</span>
      <textarea bind:value={form.note} rows="4" maxlength="2000" placeholder={place ? 'e.g. Local network 192.168.50.0/24.\nThe neighbour can restart the router.\nAlso has: Tailscale.' : 'e.g. Uses an iPhone and a Windows laptop.'}></textarea>
      <span class="hint">Every admin sees it, also read-only ones, so no passwords here.</span>
    </label>
    {#if clients.length}<p class="small muted">Gets {clients.length === 1 ? '1 connection' : `${clients.length} connections`} right away.</p>{/if}
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy || !form.name.trim()}>{busy ? 'Saving…' : owner ? 'Save' : 'Add'}</button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: var(--space-4); }
  .kinds { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-2); }
  .kinds label { display: flex; gap: var(--space-2); align-items: flex-start; padding: var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-m); cursor: pointer; }
  .kinds label.on { border-color: var(--accent); background: var(--accent-soft); }
  .kinds input { height: auto; margin-top: 4px; }
  .kinds small { display: block; color: var(--ink-2); font-size: var(--step--1); }
  textarea { width: 100%; padding: var(--space-2) var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--surface); color: var(--ink); font: inherit; resize: vertical; line-height: 1.5; }
  @media (max-width: 480px) { .kinds { grid-template-columns: 1fr; } }
</style>

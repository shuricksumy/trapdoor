<script>
  // Email a person the chosen profiles and configs, all in one message.
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { keyOf, sendable } from './owners.js';
  import ConnectionPicker from './ConnectionPicker.svelte';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), owner, title = `Email ${owner.name}'s profiles`, servers = [], onsent = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let to = $state('');
  let note = $state('');
  let chosen = $state(new Set());
  let busy = $state(false);
  let error = $state('');
  let ready = $state(null); // email set up?
  let was = false;
  // Only when it opens: the page reads the owner again every few seconds.
  $effect(() => {
    if (open && !was) {
      to = owner.email;
      note = '';
      error = '';
      chosen = new Set(owner.clients.filter(sendable).map(keyOf));
      api('/email').then((e) => (ready = !!e.enabled && !!e.host), () => (ready = false));
    }
    was = open;
  });
  const why = (c) => (sendable(c) ? '' : c.own_key ? 'Its private key is only on the device' : 'It cannot connect, so it is not sent');
  const picked = $derived(owner.clients.filter((c) => sendable(c) && chosen.has(keyOf(c))));

  async function send(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const r = await api(`/owners/${owner.id}/send`, { method: 'POST', body: { email: to.trim(), note, clients: picked.map(({ server, name }) => ({ server, name })) } });
      toast(`Sent to ${r.sent_to}.`);
      open = false;
      onsent();
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open {title} wide>
  {#if ready === false}
    <p>Email is not set up or turned off: see <a href="/notifications">Admin → Notifications</a>.</p>
  {:else}
    <form id={formId} class="form" onsubmit={send}>
      {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
      <label class="field">
        <span>Email address</span>
        <input type="email" bind:value={to} placeholder="name@example.com" autocomplete="off" required />
        <span class="hint">Kept for {owner.name}.</span>
      </label>
      <ConnectionPicker list={owner.clients} {servers} bind:chosen disabled={why} searchable={false} />
      <label class="field">
        <span>Note (optional)</span>
        <textarea rows="2" bind:value={note} placeholder="e.g. Call me if it does not work."></textarea>
      </label>
      <p class="small muted">
        One email with a file for each, what it is for and how to set it up. The files are private keys: anyone with the email can connect as {owner.name}, so untick what is not needed.
      </p>
    </form>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    {#if ready !== false}<button class="btn primary" type="submit" form={formId} disabled={busy || !to.trim() || !picked.length || picked.length > 20}>{busy ? 'Sending…' : `Send ${picked.length}`}</button>{/if}
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: var(--space-4); min-width: 0; }
  textarea { width: 100%; padding: var(--space-2) var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--surface); color: var(--ink); font: inherit; resize: vertical; }
</style>

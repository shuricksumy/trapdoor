<script>
  // Blocks every connection of a lost device, then says how it went for each.
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { blockState, keyOf, labelOf } from './owners.js';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), device, nameOf, reload } = $props();
  let results = $state(null); // null: not blocked yet
  let busy = $state(false);
  let error = $state('');
  $effect(() => {
    if (open) return;
    results = null;
    error = '';
  });
  // While the dialog is open the page goes on updating: the list is what is left to block.
  const left = $derived(blockState(device.clients).open);
  const failed = $derived(results?.filter((r) => !r.blocked) ?? []);
  const unsure = $derived(results?.filter((r) => r.blocked && r.error) ?? []);

  async function run() {
    busy = true;
    error = '';
    try {
      const r = (await api(`/devices/${device.id}/block`, { method: 'POST' })).results;
      if (r.every((x) => x.blocked && !x.error)) toast(`Blocked ${device.name}.`);
      results = r;
      reload();
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog bind:open title={!results ? `Block ${device.name}?` : failed.length ? `${device.name} is not fully blocked` : `${device.name} is blocked`}>
  {#if error}<div class="banner bad" role="alert">Could not block it: {error}</div>{/if}
  {#if !results}
    <p>For a device that is lost, stolen or not trusted any more. {left.length === 1 ? 'This connection is' : `These ${left.length} connections are`} cut now and cannot connect until you unblock {left.length === 1 ? 'it' : 'them'}:</p>
    <ul>
      {#each left as c (keyOf(c))}
        <li><span><strong>{labelOf(c)}</strong><span class="small muted">{nameOf(c.server)}</span></span>{#if c.online}<span class="pill ok">Online</span>{/if}</li>
      {/each}
    </ul>
    <p class="small muted">If another device uses one of these profiles, it is cut off too.</p>
  {:else}
    {#if failed.length}<div class="banner bad" role="alert">{failed.length === 1 ? 'One connection still works' : `${failed.length} connections still work`}. Try again when {failed.length === 1 ? 'its server' : 'their servers'} can be reached.</div>
    {:else if unsure.length}<div class="banner warn">It cannot connect again, but may still be connected now: its session could not be ended.</div>{/if}
    <ul>
      {#each results as r (keyOf(r))}
        <li>
          <span><strong>{labelOf(r)}</strong><span class="small muted">{nameOf(r.server)}</span>{#if r.error}<span class={{ small: true, why: true, bad: !r.blocked }}>{r.error}</span>{/if}</span>
          <span class="pill {!r.blocked ? 'bad' : r.error ? 'warn' : 'ok'}">{r.blocked ? 'Blocked' : 'Not blocked'}</span>
        </li>
      {/each}
    </ul>
    <p class="small muted">Found it, and nobody could have copied its profiles? Unblock each connection on its own page. Otherwise delete them and add new ones.</p>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>{results ? 'Close' : 'Cancel'}</button>
    {#if !results || failed.length || unsure.length}<button class="btn danger solid" disabled={busy} onclick={run}>{busy ? 'Blocking…' : results ? 'Try again' : 'Block'}</button>{/if}
  {/snippet}
</Dialog>

<style>
  ul { list-style: none; margin: 0; padding: 0; border: 1px solid var(--line); border-radius: var(--radius-s); max-height: 40vh; overflow-y: auto; }
  li { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); padding: var(--space-2) var(--space-3); }
  li + li { border-top: 1px solid var(--line); }
  li > span:first-child { display: grid; min-width: 0; overflow-wrap: anywhere; }
  strong { font-weight: 500; }
  .why { color: var(--ink-2); }
  .why.bad { color: var(--bad); }
  .pill { flex: none; }
</style>

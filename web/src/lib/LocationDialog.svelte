<script>
  // Where a node, person, place or device is on the map:
  // edit('node' | 'owner' | 'device', its host or id, what to call it).
  import { api } from './api.js';
  import { toast } from './state.svelte.js';
  import { formatCoords, parseCoords } from './worldMap.js';
  import Dialog from './Dialog.svelte';
  import WorldMap from './WorldMap.svelte';

  let { onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let open = $state(false);
  let of = $state({ kind: 'device', item: '', name: '' });
  let form = $state({ mode: 'ip', coords: '', name: '' });
  let busy = $state(false);
  let error = $state('');

  export async function edit(kind, item, name) {
    of = { kind, item: String(item), name };
    form = { mode: 'ip', coords: '', name: '' };
    error = '';
    try {
      const l = (await api('/locations')).find((x) => x.kind === kind && x.item === of.item);
      if (l) form = { mode: l.mode, coords: l.mode === 'set' ? formatCoords(l) : '', name: l.name };
      open = true;
    } catch (e) {
      toast(e.message, 'bad');
    }
  }
  const spot = $derived(parseCoords(form.coords));
  async function save(e) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await api('/locations', { method: 'PUT', body: { kind: of.kind, item: of.item, mode: form.mode, ...(form.mode === 'set' && { ...spot, name: form.name }) } });
      toast('Saved.');
      open = false;
      onsaved();
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
  const byIP = $derived({
    node: 'From its public address. Only as exact as the location file.',
    owner: 'Each device where its own address is.',
    device: 'From the address it connects from, or like its place. The city can be wrong.',
  }[of.kind]);
</script>

<Dialog bind:open wide title="Where is {of.name}?">
  <form id={formId} class="form" onsubmit={save}>
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
    <div class="modes" role="radiogroup" aria-label="Location">
      <label class:on={form.mode === 'ip'}><input type="radio" bind:group={form.mode} value="ip" /><span><strong>By IP address</strong><small>{byIP}</small></span></label>
      <label class:on={form.mode === 'set'}><input type="radio" bind:group={form.mode} value="set" /><span><strong>Fixed</strong><small>Always at the position you choose.</small></span></label>
      <label class:on={form.mode === 'hidden'}><input type="radio" bind:group={form.mode} value="hidden" /><span><strong>Hidden</strong><small>Not on the map.</small></span></label>
    </div>
    {#if form.mode === 'set'}
      {#if open}<div class="pick"><WorldMap label="Click where it is" wheel mark={spot} onpick={(s) => (form.coords = formatCoords(s))} /></div>{/if}
      <div class="two">
        <label class="field">
          <span>Coordinates</span>
          <input bind:value={form.coords} required autocomplete="off" placeholder="e.g. 53.35, -6.26" />
          <span class="hint">{#if form.coords && !spot}<span class="wrong">Latitude and longitude, e.g. 53.35, -6.26</span>{:else}Click on the map, or paste them from another map.{/if}</span>
        </label>
        <label class="field">
          <span>Name (optional)</span>
          <input bind:value={form.name} maxlength="64" autocomplete="off" placeholder="e.g. Dublin" />
        </label>
      </div>
    {/if}
  </form>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" form={formId} type="submit" disabled={busy || (form.mode === 'set' && !spot)}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: var(--space-4); min-width: 0; }
  .modes { display: grid; grid-template-columns: repeat(3, 1fr); gap: var(--space-2); }
  .modes label { display: flex; gap: var(--space-2); align-items: flex-start; padding: var(--space-3); border: 1px solid var(--line); border-radius: var(--radius-m); cursor: pointer; }
  .modes label.on { border-color: var(--accent); background: var(--accent-soft); }
  .modes input { flex: none; width: 14px; height: 14px; margin-top: 4px; }
  .modes small { display: block; color: var(--ink-2); font-size: var(--step--1); }
  .pick { height: 280px; border-radius: var(--radius-m); overflow: hidden; }
  .two { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-4); }
  .field { min-width: 0; }
  .wrong { color: var(--bad); }
  @media (max-width: 620px) { .modes, .two { grid-template-columns: 1fr; } .pick { height: 220px; } }
</style>

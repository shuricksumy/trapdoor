<script>
  // Speed and usage limits of one client (row: from GET /limits → clients), or
  // the server's defaults (row = null). data: the whole answer of GET /limits.
  import { api } from './api.js';
  import { currentServer, toast } from './state.svelte.js';
  import { clientName } from './names.svelte.js';
  import { fromForm, overText, ownGroups, periodText, quotaText, speedPair, toForm, typeSpeed } from './limits.js';
  import Dialog from './Dialog.svelte';

  let { open = $bindable(false), row = null, data = null, onsaved = () => {} } = $props();
  const formId = $props.id(); // its own: a page can hold this dialog twice
  let form = $state(null);
  let own = $state({});
  let error = $state('');
  let busy = $state(false);

  const def = $derived(data?.default);
  const linked = $derived(data?.server?.link_down > 0 || data?.server?.link_up > 0);
  const speedHint = typeSpeed[currentServer()?.type] ?? typeSpeed.openvpn;

  let was = false;
  $effect(() => {
    if (open && !was) {
      form = toForm(row ? row.limit : def);
      own = row ? ownGroups(row.own) : { speed: true, usage: true, over: true, prio: true };
      error = '';
    }
    was = open;
  });

  async function save(e) {
    e?.preventDefault();
    let body;
    try {
      body = fromForm(form, own);
    } catch (err) {
      error = err.message;
      return;
    }
    busy = true;
    try {
      const saved = await api(row ? `/limits/clients/${encodeURIComponent(row.name)}` : '/limits/default', { method: 'PUT', body });
      open = false;
      toast(row ? `Limits of ${clientName(row.name)} saved` : 'Defaults saved');
      onsaved(saved);
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
  const defaultOf = (g) =>
    g === 'speed' ? speedPair(def.down, def.up) : g === 'usage' ? (def.quota_mb ? `${quotaText(def.quota_mb)} ${periodText[def.period]}` : 'no limit') : g === 'prio' ? def.priority : overText(def);
</script>

<Dialog bind:open title={row ? `Limits of ${clientName(row.name)}` : 'Defaults for every client'}>
  {#if form}
    <form class="dlg" onsubmit={save} id={formId}>
      <!-- In the legend: a disabled fieldset keeps its legend's controls usable. -->
      {#snippet group(key, title)}
        <legend>
          {#if row}
            <label class="check own">
              <input type="checkbox" bind:checked={own[key]} />
              <span><strong>{title}</strong> <span class="faint">{own[key] ? 'its own' : `the default: ${defaultOf(key)}`}</span></span>
            </label>
          {:else}
            <strong class="gtitle">{title}</strong>
          {/if}
        </legend>
      {/snippet}

      <fieldset disabled={!!row && !own.speed}>
        {@render group('speed', 'Speed')}
        <div class="row">
          <label class="field"><span>Download, Mbit/s</span><input bind:value={form.down} inputmode="decimal" placeholder="unlimited" /></label>
          <label class="field"><span>Upload, Mbit/s</span><input bind:value={form.up} inputmode="decimal" placeholder="unlimited" /></label>
        </div>
        <p class="info">ⓘ {speedHint} The server's own network and its plan set a limit too; a speed above what the server can do changes nothing.</p>
      </fieldset>

      <fieldset disabled={!!row && !own.prio}>
        {@render group('prio', 'Priority')}
        <select bind:value={form.priority} aria-label="Priority">
          <option value="high">High: goes first when the link is busy</option>
          <option value="normal">Normal</option>
          <option value="low">Low: gets what is left</option>
        </select>
        {#if !linked}<p class="info warn">Priorities need the server's link speed: set it on the Limits page, in Server settings.</p>{/if}
      </fieldset>

      <fieldset disabled={!!row && !own.usage}>
        {@render group('usage', 'Usage limit')}
        <div class="row">
          <label class="field"><span>GB (both directions)</span><input bind:value={form.quota} inputmode="decimal" placeholder="no limit" /></label>
          <label class="field"><span>Per</span>
            <select bind:value={form.period}><option value="day">day</option><option value="week">week (from Monday)</option><option value="month">month</option></select>
          </label>
        </div>
      </fieldset>

      <fieldset disabled={!!row && !own.over}>
        {@render group('over', 'When the limit is reached')}
        <label class="check"><input type="radio" name="over" value={false} bind:group={form.block} /><span>Slow down to</span></label>
        <div class="row indent">
          <label class="field"><span>Download, Mbit/s</span><input bind:value={form.slow_down} inputmode="decimal" disabled={form.block} /></label>
          <label class="field"><span>Upload, Mbit/s</span><input bind:value={form.slow_up} inputmode="decimal" disabled={form.block} /></label>
        </div>
        <label class="check"><input type="radio" name="over" value={true} bind:group={form.block} /><span>Block until the period ends <span class="faint">(stays connected, nothing gets through)</span></span></label>
      </fieldset>
      {#if error}<p class="err" role="alert">{error}</p>{/if}
    </form>
  {/if}
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" type="submit" form={formId} disabled={busy}>{busy ? 'Saving…' : 'Save'}</button>
  {/snippet}
</Dialog>

<style>
  .dlg { display: grid; gap: var(--space-4); }
  fieldset { display: grid; gap: var(--space-2); margin: 0; padding: 0 0 var(--space-3); border: 0; border-bottom: 1px solid var(--line); min-width: 0; }
  fieldset:last-of-type { border-bottom: 0; }
  fieldset:disabled .row, fieldset:disabled > .check:not(.own) { opacity: 0.45; }
  .own { align-items: flex-start; }
  .own input, .check input { height: auto; }
  .gtitle { display: block; }
  legend { padding: 0; margin-bottom: var(--space-1); }
  input:disabled { opacity: 0.55; }
  .row { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-3); }
  .indent { padding-left: 24px; }
  .info { margin: 0; padding: var(--space-2) var(--space-3); border-radius: var(--radius-s); background: var(--sunken); color: var(--ink-2); font-size: var(--step--1); line-height: 1.45; }
  .info.warn { background: var(--warn-soft); color: var(--warn); }
  .err { margin: 0; color: var(--bad); }
  @media (max-width: 640px) { .indent { padding-left: 0; } }
</style>

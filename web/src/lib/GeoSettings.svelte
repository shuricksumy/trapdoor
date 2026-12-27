<script>
  // Whether clients are put on the map by their IP address.
  import Fold from './Fold.svelte';
  import { api, poll } from './api.js';
  import { toast } from './state.svelte.js';

  let info = $state(null);
  let error = $state('');
  let saving = $state(false);
  const load = () => api('/geo').then((i) => ((info = i), (error = '')), (e) => (error = e.message));
  const every = $derived(info?.enabled && !info.ready && !info.error ? 3000 : 60000); // waiting for the file
  $effect(() => poll(load, every));

  async function set(enabled) {
    saving = true;
    try {
      info = await api('/geo', { method: 'PUT', body: { enabled } });
      toast(enabled ? 'The location file is being downloaded.' : 'Turned off, and the location file is deleted.');
      setTimeout(load, 1000);
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      saving = false;
    }
  }
  const summary = $derived(!info ? '' : !info.enabled ? 'off' : info.downloading ? 'downloading' : info.ready ? 'on' : 'no file yet');
</script>

<Fold id="geo" title="Locations on the map" {summary}>
  {#if error}
    <div class="panel-body"><div class="banner bad" role="alert">Could not load the setting: {error}</div></div>
  {:else if !info}
    <p class="panel-body muted">Loading…</p>
  {:else}
    <div class="panel-body body">
      <p class="muted small">
        Home shows clients on a world map. To find them by their IP address, trapdoor downloads the free city file of
        <a href="https://db-ip.com" target="_blank" rel="noopener noreferrer">DB-IP</a>, about 60 MB once a month (125 MB on the disk). Addresses are looked up on this server and sent to nobody.
      </p>
      <label class="check">
        <input type="checkbox" checked={info.enabled} disabled={saving} onchange={(e) => set(e.currentTarget.checked)} />
        <span>Find clients by their IP address</span>
      </label>
      {#if info.enabled}
        <p class="muted small">{#if info.downloading}Downloading…{:else if info.error}The last download failed: {info.error}. It is tried again in some hours.{:else if info.ready}The file is from {info.month}.{/if}</p>
      {/if}
    </div>
  {/if}
</Fold>

<style>
  .body { display: grid; gap: var(--space-3); }
  .check { display: flex; gap: var(--space-2); align-items: center; }
</style>

<script>
  // Check a backup file from this device: nothing is restored or kept.
  import Fold from './Fold.svelte';
  import BackupReport from './BackupReport.svelte';
  import { upload } from './api.js';

  let file = $state(null);
  let pass = $state('');
  let busy = $state(false);
  let error = $state('');
  let report = $state(null);

  async function check(e) {
    e.preventDefault();
    busy = true;
    error = '';
    report = null;
    try {
      const form = new FormData();
      form.append('passphrase', pass); // before the file: the file is read as it arrives
      form.append('file', file);
      report = await upload('/api/v1/backups/check', form);
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<Fold id="backup-check" title="Check a backup" summary="is the file good, and what is in it">
  <form class="panel-body form" onsubmit={check}>
    <p class="muted small">
      Reads a backup file to its end, checks its passphrase and says what is inside. Nothing is restored, and the file is not kept.
    </p>
    {#if error}<div class="banner bad" role="alert">{error}</div>{/if}
    <label class="field">
      <span>Backup file</span>
      <input type="file" accept=".tdbackup,.gz,.tgz" required onchange={(e) => { file = e.currentTarget.files[0] ?? null; report = null; error = ''; }} />
    </label>
    <label class="field">
      <span>Passphrase</span>
      <input type="password" bind:value={pass} autocomplete="off" />
      <span class="hint">Empty for a file that is not encrypted (.tar.gz).</span>
    </label>
    <div><button class="btn primary" type="submit" disabled={busy || !file}>{busy ? 'Checking…' : 'Check'}</button></div>
    {#if report}<BackupReport {report} />{/if}
  </form>
</Fold>

<style>
  .form { display: grid; gap: var(--space-4); }
</style>

<script>
  // The result of checking a backup: whether it can be restored, and what is in it.
  import { bytes } from './format.js';
  import { checkTitle, partName, partServers, howToRestore } from './backupCheck.js';
  let { report } = $props();
  const made = $derived(new Date(report.created).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }));
</script>

<div class="report">
  {#if report.problems?.length}
    <div class="banner warn" role="status">
      The file can be read to its end, but not everything is in it:
      <ul>{#each report.problems as p (p)}<li>{p}</li>{/each}</ul>
    </div>
  {:else}
    <div class="banner ok" role="status">This backup is fine: the whole file was read and nothing is damaged or missing.</div>
  {/if}
  <p><strong>{checkTitle(report)}</strong></p>
  <p class="muted small">{made} · trapdoor {report.version} · {report.encrypted ? 'encrypted, the passphrase is right' : 'not encrypted: keep it private, it holds keys'}</p>
  <ul class="parts">
    {#each report.contents as p (p.name)}
      <li>
        <span>{partName(p.name)}</span>
        <span class="faint small nowrap">{p.files} {p.files === 1 ? 'file' : 'files'}, {bytes(p.bytes)}</span>
        {#if partServers(p)}<span class="small muted wide">{partServers(p)}</span>{/if}
      </li>
    {/each}
  </ul>
  <p class="muted small">{howToRestore(report)}</p>
</div>

<style>
  .report { display: grid; gap: var(--space-3); }
  .report p { margin: 0; }
  .banner ul { margin: var(--space-1) 0 0; padding-left: 1.2em; }
  .parts { list-style: none; margin: 0; padding: 0; border-top: 1px solid var(--line); }
  .parts li { display: grid; grid-template-columns: 1fr auto; gap: 2px var(--space-3); padding: 8px 0; border-bottom: 1px solid var(--line); }
  .wide { grid-column: 1 / -1; overflow-wrap: anywhere; }
  .nowrap { white-space: nowrap; }
</style>

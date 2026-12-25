<script>
  // On the Admin pages: a newer release is out.
  import { hideUpdate, settings, updateShown } from './state.svelte.js';
  import { updateText } from './version.js';
</script>

{#if updateShown()}
  <div class="banner update" role="status">
    <span>
      <strong>{updateText(settings.update, settings.version)}</strong>
      <a href={settings.update.url} target="_blank" rel="noopener noreferrer">What is new</a>.
      To update, on the server: <code>docker compose pull && docker compose up -d</code> (if <code>TD_IMAGE</code> in <code>.env</code> names a version, change it first).
    </span>
    <button class="btn small" onclick={hideUpdate} title="Not shown again until the next release">Hide</button>
  </div>
{/if}

<style>
  .update { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); margin-bottom: var(--space-5); background: var(--accent-soft); color: var(--ink); }
  @media (max-width: 640px) { .update { align-items: flex-start; flex-direction: column; } }
</style>

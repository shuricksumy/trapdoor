<script>
  // "Add connection" on a device leads to the Clients page of a server: says
  // for which device, and the way back.
  import { devicePage } from './owners.js';
  let { target } = $props();
</script>

{#if target}
  <div class="banner ok for" role="status"><span>New clients added now go on <strong>{target.name}</strong>.</span><a href={devicePage(target.id)}>← Back to {target.name}</a></div>
{/if}

<style>
  .for { display: flex; flex-wrap: wrap; justify-content: space-between; gap: var(--space-2) var(--space-4); margin-bottom: var(--space-3); }
</style>

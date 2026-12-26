<script>
  // Asks before a WireGuard / AmneziaWG client is deleted.
  import Dialog from './Dialog.svelte';
  import { peerAction } from './clientActions.js';

  let { open = $bindable(false), name = '', ondone = () => {} } = $props();
  async function run() {
    if (!(await peerAction(name, 'delete'))) return;
    open = false;
    ondone();
  }
</script>

<Dialog bind:open title="Delete this client?">
  <p><strong>{name}</strong> can no longer connect, and its address is freed. The device needs a new client and a new config to connect again. This cannot be undone.</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn danger solid" onclick={run}>Delete</button>
  {/snippet}
</Dialog>

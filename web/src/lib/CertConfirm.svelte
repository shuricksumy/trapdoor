<script>
  // Asks before an OpenVPN client is revoked, renewed or deleted.
  import Dialog from './Dialog.svelte';
  import { certAction } from './clientActions.js';

  let { open = $bindable(false), kind = '', name = '', ondone = () => {} } = $props();
  const texts = {
    revoke: {
      title: 'Revoke this client?',
      body: 'The device is disconnected now and cannot connect again. You can restore it later.',
      button: 'Revoke',
    },
    delete: {
      title: 'Delete this client?',
      body: 'Its keys are deleted. The certificate stays blocked until it expires, so the old profile can never connect again. This cannot be undone.',
      button: 'Delete',
    },
    renew: {
      title: 'Renew this certificate?',
      body: 'A new certificate is issued with the same key. The old profile stops working: download the new one and install it on the device.',
      button: 'Renew',
    },
  };

  async function run() {
    if (!(await certAction(kind, name))) return;
    open = false;
    ondone(kind);
  }
</script>

<Dialog bind:open title={texts[kind]?.title ?? ''}>
  <p><strong>{name}</strong>: {texts[kind]?.body}</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn {kind === 'renew' ? 'primary' : 'danger solid'}" onclick={run}>{texts[kind]?.button}</button>
  {/snippet}
</Dialog>

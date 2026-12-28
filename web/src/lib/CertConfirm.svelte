<script>
  // Asks before a client is blocked or unblocked, or an OpenVPN client is
  // renewed or deleted.
  import Dialog from './Dialog.svelte';
  import { certAction, peerAction } from './clientActions.js';

  let { open = $bindable(false), kind = '', name = '', ondone = () => {} } = $props();
  const block = { title: 'Block this client?', button: 'Block', body: 'It is disconnected now and cannot connect until you unblock it.' };
  const unblock = {
    title: 'Unblock this client?',
    button: 'Unblock',
    body: 'The profile it has works again. If the device was lost and somebody could have copied the profile, do not unblock it: delete this client and add a new one.',
  };
  const texts = {
    disable: block,
    enable: unblock,
    unrevoke: unblock,
    revoke: { ...block, body: `${block.body} Its certificate is revoked.` },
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
    const peer = kind === 'disable' || kind === 'enable';
    if (!(await (peer ? peerAction(name, kind) : certAction(kind, name)))) return;
    open = false;
    ondone(kind);
  }
</script>

<Dialog bind:open title={texts[kind]?.title ?? ''}>
  <p><strong>{name}</strong>: {texts[kind]?.body}</p>
  {#snippet actions()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn {kind === 'renew' || texts[kind] === unblock ? 'primary' : 'danger solid'}" onclick={run}>{texts[kind]?.button}</button>
  {/snippet}
</Dialog>

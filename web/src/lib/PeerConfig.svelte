<script>
  // A WireGuard / AmneziaWG client's config with its QR code, and the way to
  // email it: call show(name, ownKey) or email(name) on the component.
  import qrcode from 'qrcode-generator';
  import { api, apiURL } from './api.js';
  import { currentServer } from './state.svelte.js';
  import Dialog from './Dialog.svelte';
  import SendProfile from './SendProfile.svelte';

  let { emails = {}, onsent = () => {} } = $props();
  const app = currentServer()?.type === 'amneziawg' ? 'AmneziaWG' : 'WireGuard';

  // Config and QR code
  let conf = $state({ open: false, name: '', text: '', error: '', ownKey: false });
  export async function show(name, ownKey = false) {
    conf = { open: true, name, text: '', error: '', ownKey };
    try {
      conf.text = await api(`/peers/${encodeURIComponent(name)}/conf`);
    } catch (e) {
      conf.error = e.message;
    }
  }
  const qrSvg = $derived.by(() => {
    if (!conf.text) return '';
    try {
      const qr = qrcode(0, 'L');
      qr.addData(conf.text);
      qr.make();
      return qr.createSvgTag({ cellSize: 4, margin: 2, scalable: true });
    } catch {
      return '';
    }
  });

  // Email the config (with its QR code as a GIF).
  let mailing = $state({ open: false, name: '', qr: '' });
  export async function email(name) {
    let qr = '';
    try {
      const text = conf.name === name && conf.text ? conf.text : await api(`/peers/${encodeURIComponent(name)}/conf`);
      const code = qrcode(0, 'L');
      code.addData(text);
      code.make();
      qr = code.createDataURL(5, 20).split(',')[1] ?? '';
    } catch {
      /* without the QR code then */
    }
    conf.open = false;
    mailing = { open: true, name, qr };
  }
</script>

<Dialog bind:open={conf.open} title="Config for {conf.name}">
  {#if conf.error}
    <div class="banner bad" role="alert">{conf.error}</div>
  {:else if !conf.text}
    <p class="muted">Loading…</p>
  {:else}
    <div class="conf-wrap">
      {#if qrSvg}<div class="qr" role="img" aria-label="QR code with the {app} config">{@html qrSvg}</div>{/if}
      <div class="conf-side">
        <p class="small muted">Open the {app} app, choose “Add a tunnel” and scan the code. On a computer, download the file and import it.</p>
        {#if conf.ownKey}
          <p class="small warn-text">This client uses its own key: replace the PrivateKey line with the device's private key before importing (the QR code has the placeholder).</p>
        {:else}
          <p class="small muted">The config holds the client's private key. Share it only with the person who uses this device.</p>
        {/if}
      </div>
    </div>
    <pre class="conf">{conf.text}</pre>
  {/if}
  {#snippet actions()}
    {#if conf.text}
      <a class="btn" href={apiURL(`/peers/${encodeURIComponent(conf.name)}/conf`)} download="{conf.name}.conf">Download</a>
      {#if !conf.ownKey}<button class="btn" onclick={() => email(conf.name)}>Email…</button>{/if}
    {/if}
    <button class="btn primary" onclick={() => (conf.open = false)}>Done</button>
  {/snippet}
</Dialog>

<SendProfile bind:open={mailing.open} name={mailing.name} qr={mailing.qr} email={emails[mailing.name] ?? ''} onsent={(to) => onsent(mailing.name, to)} />

<style>
  .warn-text { color: var(--warn); }
  .conf-wrap { display: grid; grid-template-columns: 180px 1fr; gap: var(--space-4); align-items: center; }
  .qr { width: 180px; padding: 6px; background: #fff; border-radius: var(--radius-s); line-height: 0; }
  .qr :global(svg) { width: 100%; height: auto; }
  .conf-side { display: grid; gap: var(--space-2); }
  .conf {
    margin: 0;
    max-height: 200px;
    overflow: auto;
    padding: var(--space-3);
    background: var(--sunken);
    border-radius: var(--radius-s);
    font-family: var(--mono);
    font-size: 12px;
    white-space: pre-wrap;
    word-break: break-all;
    user-select: all;
  }
  @media (max-width: 760px) { .conf-wrap { grid-template-columns: 1fr; justify-items: start; } }
</style>

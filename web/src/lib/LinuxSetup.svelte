<script>
  // How to run an OpenVPN client as a service on a Linux machine, with the
  // commands for this client: the first time, and with a new profile later.
  import { api, apiURL } from './api.js';
  import { toast } from './state.svelte.js';
  import { asksLogin, linuxSteps, loginProblem } from './linuxSetup.js';
  import Dialog from './Dialog.svelte';

  // auth: GET …/auth; onlogin: opens the client's login settings
  let { open = $bindable(false), name, auth, onlogin = () => {} } = $props();

  let asks = $state(null); // null: not known yet
  let error = $state('');
  $effect(() => {
    if (!open) return;
    error = '';
    api('/client-template').then((t) => (asks = asksLogin(t.raw)), (e) => (error = e.message));
  });
  const problem = $derived(loginProblem(asks, auth));
  const s = $derived(linuxSteps(name, !!asks));

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast('Copied.');
    } catch {
      toast('Select the text and copy it.', 'bad');
    }
  }
</script>

{#snippet cmd(text)}
  <div class="cmd"><code class="mono">{text}</code><button type="button" class="btn small" onclick={() => copy(text)}>Copy</button></div>
{/snippet}

<Dialog bind:open title="Set up {name} on Linux" wide>
  {#if error}
    <div class="banner bad" role="alert">{error}</div>
  {:else if asks === null || !auth}
    <p class="muted">Loading…</p>
  {:else if problem}
    <div class="banner warn">
      {#if problem === 'code'}This client logs in with an authenticator code, which changes every 30 seconds, so a machine cannot connect by itself. Turn the authenticator off for this client and set a static password.
      {:else}The profile asks for a login, but this client has no password, so OpenVPN would stop and ask for one. Set a static password first.{/if}
    </div>
    <div><button class="btn primary" onclick={onlogin}>Change login</button></div>
  {:else}
    <p class="muted small">For a server, a mini PC or a Raspberry Pi: it connects at every start{asks ? ' and logs in by itself' : ''}.</p>
    <ol>
      <li>
        <p><strong>Download the profile for Linux.</strong>{#if asks}{' '}It already names the password file, unlike the normal one.{/if}</p>
        <a class="btn small primary" href={apiURL(`/certs/${encodeURIComponent(name)}/ovpn?for=linux`)} download="{name}.conf">Download {name}.conf</a>
      </li>
      <li>
        <p><strong>Copy it to the machine</strong>, from the folder it was downloaded to. Put in your user and the machine's address. Not needed if you downloaded it there.</p>
        {@render cmd(s.copy)}
      </li>
      <li>
        <p><strong>First time only:</strong> on the machine, install OpenVPN (on Fedora: <code>dnf</code> instead of <code>apt</code>).</p>
        {@render cmd(s.packages)}
        {#if asks}
          <p>Save the password. It asks for this client's static password and shows nothing while you type. Do this again only when the password changes.</p>
          {@render cmd(s.password)}
        {/if}
      </li>
      <li>
        <p><strong>Install the profile and connect</strong>, on the machine, in the folder with the file.</p>
        {@render cmd(s.install)}
      </li>
    </ol>
    <p class="later"><strong>New profile later?</strong> Repeat steps 1, 2 and 4.{#if asks}{' '}The password stays.{/if}</p>

    <details>
      <summary>It does not connect{asks ? ', or asks for a password' : ''}</summary>
      <div class="help">
        <p>See what it does, and why it stopped:</p>
        {@render cmd(s.status)}
        {@render cmd(s.log)}
        {#if asks}
          <p><strong>It asks for a username:</strong> the installed profile does not name the password file, as in the normal download. Stop it and clear the question, then repeat steps 1, 2 and 4:</p>
          {@render cmd(s.unstick)}
          <p><strong><code>AUTH_FAILED</code> in the log:</strong> the saved password is wrong. Save it again (step 3) and do step 4.</p>
        {/if}
      </div>
    </details>
    <details>
      <summary>Remove it from the machine</summary>
      <div class="help">{@render cmd(s.remove)}</div>
    </details>
  {/if}
  {#snippet actions()}<button class="btn" onclick={() => (open = false)}>Close</button>{/snippet}
</Dialog>

<style>
  ol { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-4); margin: 0; padding: 0; list-style: none; counter-reset: step; }
  ol > li { position: relative; padding-left: 36px; counter-increment: step; }
  ol > li::before { content: counter(step); position: absolute; left: 0; top: 0; display: grid; place-items: center; width: 24px; height: 24px; border-radius: 50%; background: var(--accent-soft); color: var(--accent); font-size: var(--step--1); font-weight: 600; }
  li, .help { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-2); justify-items: start; }
  .help { padding-top: var(--space-3); }
  .cmd { display: flex; align-items: center; gap: var(--space-2); width: 100%; }
  .cmd code { flex: 1; min-width: 0; padding: 8px 10px; border: 1px solid var(--line); border-radius: var(--radius-s); background: var(--sunken); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; user-select: all; }
  p code { font-family: var(--mono); font-size: 12px; }
  .later { padding: var(--space-3); border-radius: var(--radius-s); background: var(--accent-soft); }
  summary { cursor: pointer; color: var(--ink-2); font-weight: 500; }
</style>

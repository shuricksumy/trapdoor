<script>
  // On every page while emergency access is on, on any server: for whom, how
  // long, where the device is, and the way to end it.
  import { api, poll } from './api.js';
  import { emergencies, selectServer, servers, setEmergencies, toast, navigate } from './state.svelte.js';
  import { activeOn, emergencyText, timeLeft } from './emergency.js';

  let now = $state(new Date());
  let busy = $state('');
  const on = $derived(activeOn(servers.list.map((s) => ({ ...s, emergency: emergencies.map[s.id] })), now));
  const any = $derived(on.length > 0);

  // Faster than the other numbers: somebody is waiting for the device.
  $effect(() => {
    if (!any) return;
    return poll(async () => {
      now = new Date();
      const st = await api('/status');
      if (st.agent) setEmergencies(st.agent.servers);
    }, 5000);
  });

  async function end(server, client) {
    busy = server.id;
    try {
      await api(`/servers/${encodeURIComponent(server.id)}/emergency`, { method: 'DELETE' });
      delete emergencies.map[server.id];
      toast(`Emergency access for ${client} ended. The server is as strict as before.`);
    } catch (e) {
      toast(e.message, 'bad');
    } finally {
      busy = '';
    }
  }
</script>

{#each on as { server, e } (server.id)}
  {@const t = emergencyText(e)}
  <div class="em" role="status">
    <svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true"><path d="M12 3l9.5 17h-19zM12 10v4M12 17h.01" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" /></svg>
    <div class="text">
      <strong>Emergency access is on for <a href="/clients?q={encodeURIComponent(e.client)}" onclick={(ev) => { ev.preventDefault(); selectServer(server.id); navigate(`/clients?q=${encodeURIComponent(e.client)}`); }}>{e.label || e.client}</a></strong>
      <span class="left">{timeLeft(e.until, now)} left{servers.list.length > 1 ? ` · ${server.name}` : ''}</span>
      <p class={t.tone}>{t.text}</p>
    </div>
    <button class="btn small admin-only" disabled={busy === server.id} onclick={() => end(server, e.label || e.client)}>{busy === server.id ? 'Ending…' : 'End now'}</button>
  </div>
{/each}

<style>
  .em {
    display: flex; align-items: center; gap: var(--space-3); margin-bottom: var(--space-4); padding: var(--space-3) var(--space-4);
    border: 1px solid var(--bad); border-left-width: 5px; border-radius: var(--radius-s); background: var(--bad-soft);
  }
  .em svg { flex: none; color: var(--bad); }
  .text { flex: 1; min-width: 0; }
  strong { color: var(--bad); font-weight: 600; }
  strong a { color: inherit; }
  .left { margin-left: var(--space-2); font-size: var(--step--1); color: var(--ink-2); }
  p { margin: 2px 0 0; font-size: var(--step--1); color: var(--ink); overflow-wrap: anywhere; }
  .btn { flex: none; }
  @media (max-width: 560px) {
    .em { flex-wrap: wrap; align-items: flex-start; }
    .left { display: block; margin-left: 0; }
    .btn { width: 100%; justify-content: center; }
  }
</style>

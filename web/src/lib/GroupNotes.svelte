<script>
  // What needs attention in the selected server's group, above its clients.
  import { currentServer, readOnly, servers, summaryOf } from './state.svelte.js';
  import { groupNotes, isGroup, memberName, oldProfilesText } from './group.js';
  import { nodeOf } from './location.js';

  // label: a client's name → its display name. sv: the server (default: the selected one).
  let { sv = null, label = undefined, profiles = true } = $props();
  const s = $derived(sv ?? summaryOf(servers.current) ?? currentServer());
  const g = $derived(isGroup(s) ? s.group : null);
  const notes = $derived(g ? groupNotes(g, (id) => memberName(g, id, (h) => nodeOf(h).name), label) : []);
  const old = $derived(g && profiles ? oldProfilesText(g) : '');
</script>

{#each notes as n (n.text)}<div class="banner {n.tone}" role={n.tone === 'bad' ? 'alert' : 'status'}>{n.text}</div>{/each}
{#if old}
  <details class="banner warn">
    <summary>{old}</summary>
    <p>{g.old_profiles.map((c) => label?.(c) ?? c).join(', ')}</p>
    {#if !readOnly()}<p>Download the profile on the client's page, or send it from there.</p>{/if}
  </details>
{/if}

<style>
  .banner { margin-bottom: var(--space-3); overflow-wrap: anywhere; }
  summary { cursor: pointer; }
  p { margin: var(--space-2) 0 0; }
</style>

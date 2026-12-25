<script>
  // The menu on a phone: four pages used most and "More", a panel with the
  // rest (the ten pages do not fit in one row).
  import { route, session, settings, updateShown, repoURL, versionURL, shortVersion } from './state.svelte.js';
  import ThemeSwitch from './ThemeSwitch.svelte';

  let { pages, gear, isActive = (p) => route.path === p.path } = $props();
  // With Home (several servers) it takes Traffic's place in the bar.
  const inBar = $derived(pages.some((p) => p.path === '/') ? ['/', '/overview', '/clients', '/sessions'] : ['/overview', '/clients', '/sessions', '/statistics']);
  const tabs = $derived(pages.filter((p) => inBar.includes(p.path)));
  const rest = $derived(pages.filter((p) => !inBar.includes(p.path)));
  const dots = 'M5 12h.01M12 12h.01M19 12h.01';

  let sheet = $state();
  let open = $state(false);
  const close = () => sheet?.close();
</script>

{#snippet icon(d, width = 1.8)}
  <svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true">
    <path {d} fill="none" stroke="currentColor" stroke-width={width} stroke-linecap="round" stroke-linejoin="round" />
  </svg>
{/snippet}

<nav class="tabbar" aria-label="Main">
  {#each tabs as p (p.path)}
    <a href={p.path} class={{ tab: true, active: isActive(p) }} aria-current={isActive(p) ? 'page' : undefined}>
      {@render icon(p.icon)}<span>{p.label}</span>
    </a>
  {/each}
  <button
    type="button"
    class={{ tab: true, active: !tabs.some(isActive) }}
    aria-haspopup="dialog"
    aria-expanded={open}
    onclick={() => { sheet.showModal(); open = true; }}
  >
    {@render icon(dots, 3)}<span>More</span>
  </button>
</nav>

<!-- Native <dialog>: focus trap and Esc come for free; a tap outside closes it. -->
<dialog bind:this={sheet} aria-label="More pages" onclose={() => (open = false)} onclick={(e) => e.target === sheet && close()}>
  <div class="inner">
    <div class="tiles">
      {#each rest as p (p.path)}
        <a href={p.path} class={{ tile: true, active: isActive(p) }} aria-current={isActive(p) ? 'page' : undefined} onclick={close}>
          {@render icon(p.icon)}<span>{p.label}</span>
        </a>
      {/each}
    </div>
    <div class="admin">
      <a href="/servers" class="row" onclick={close}>{@render icon(gear, 1.6)}<span>Admin<small>{updateShown() ? `Trapdoor ${settings.update.version} is out` : 'Servers, nodes, admins, backups, notifications, audit log'}</small></span></a>
      <a href="/account" class="row" onclick={close}>
        <span class="avatar" aria-hidden="true">{session.user.username.slice(0, 1).toUpperCase()}</span><span>{session.user.username}<small>My account, log out</small></span>
      </a>
    </div>
    <ThemeSwitch />
    <div class="foot">
      <span>{#if settings.version}<a href={versionURL(settings.version)} target="_blank" rel="noopener noreferrer">{shortVersion(settings.version)}</a>{' · '}{/if}<a href={repoURL} target="_blank" rel="noopener noreferrer">GitHub</a></span>
      <button type="button" class="btn small" onclick={close}>Close</button>
    </div>
  </div>
</dialog>

<style>
  .tabbar { display: none; }

  dialog {
    width: 100%;
    max-width: 560px;
    max-height: 85vh;
    margin: auto auto 0;
    padding: 0;
    border: 1px solid var(--line);
    border-bottom: 0;
    border-radius: 16px 16px 0 0;
    background: var(--surface);
    color: var(--ink);
    box-shadow: var(--shadow);
  }
  dialog::backdrop { background: rgb(10 16 18 / 45%); }
  .inner { display: grid; gap: var(--space-4); padding: var(--space-4) var(--space-4) calc(var(--space-4) + env(safe-area-inset-bottom)); }
  .tiles { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: var(--space-2); }
  a { color: inherit; text-decoration: none; }
  .tile {
    display: grid;
    justify-items: center;
    gap: 6px;
    padding: var(--space-3) var(--space-1);
    border-radius: var(--radius-m);
    background: var(--sunken);
    color: var(--ink-2);
    font-size: var(--step--1);
    font-weight: 500;
  }
  .active { color: var(--accent); }
  .tile.active { background: var(--accent-soft); }
  .admin { display: grid; border-block: 1px solid var(--line); padding-block: var(--space-2); }
  .row { display: flex; align-items: center; gap: var(--space-3); min-height: 48px; font-weight: 500; }
  .row small { display: block; color: var(--ink-3); font-weight: 400; font-size: var(--step--1); }
  .row :global(svg) { flex: none; color: var(--ink-2); }
  .avatar { display: grid; place-items: center; flex: none; width: 24px; height: 24px; border-radius: 50%; background: var(--sunken); font-size: var(--step--1); font-weight: 600; }
  .foot { display: flex; align-items: center; justify-content: space-between; color: var(--ink-3); font-size: var(--step--1); }

  @media (max-width: 760px) {
    .tabbar {
      position: fixed;
      inset: auto 0 0 0;
      z-index: 40;
      display: grid;
      grid-template-columns: repeat(5, minmax(0, 1fr));
      padding: 4px 4px calc(4px + env(safe-area-inset-bottom));
      border-top: 1px solid var(--line);
      background: var(--surface);
    }
    .tab {
      display: grid;
      justify-items: center;
      align-content: center;
      gap: 3px;
      min-height: 52px;
      padding: 0;
      border: 0;
      border-radius: var(--radius-m);
      background: none;
      color: var(--ink-2);
      font: inherit;
      font-size: 11px;
      font-weight: 500;
      line-height: 1.2;
      cursor: pointer;
    }
    .tab.active { color: var(--accent); background: var(--accent-soft); }
  }
</style>

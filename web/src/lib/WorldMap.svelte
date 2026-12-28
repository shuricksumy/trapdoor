<script module>
  // The land is the same for every map; it is loaded when the first one is shown.
  let shapes;
  const load = () => (shapes ??= import('./worldData.js').then((d) => ({ dots: landPath(d.land), borders: d.borders })));
  // The detailed one, when someone zooms in for the first time.
  let details;
  const loadDetail = () => (details ??= import('./worldDetail.js').then((d) => ({ bits: atob(d.land), rings: rings(d.borders, d.scale), scale: d.scale })));
  import { landPath, rings } from './worldMap.js';
</script>

<script>
  // A world map with nodes, clients and lines between them. Drag to
  // move, buttons (or pinch, or Ctrl + wheel) to zoom. onselect(dot) when a dot is
  // clicked, selected: "server/name" of a client in the chosen dot; onpick({ lat, lon }) makes it a map to choose a position on.
  import { onMount } from 'svelte';
  import { clampView, clusters, dotsIn, fitView, links, nodeMarks, project, titleOf, unproject, visibleRings, worldView, zoomView } from './worldMap.js';

  let { nodes = [], clients = [], selected = '', onselect = null, onpick = null, mark = null, wheel = false, label = 'World map', noun = 'clients', children } = $props();

  let shape = $state({ dots: '', borders: '' });
  onMount(() => void load().then((s) => (shape = s), () => {})); // without it: only the dots
  let width = $state(0);
  let height = $state(0);
  const aspect = $derived(width && height ? width / height : 2);

  const spots = $derived([...nodes, ...clients].filter((x) => x.spot).map((x) => x.spot));
  let moved = $state(null); // the view someone chose; null: everything on the map
  const auto = $derived(onpick ? (mark ? fitView([mark], aspect, 60) : worldView(aspect)) : fitView(spots, aspect));
  const view = $derived(moved ? clampView({ ...moved, h: moved.w / aspect, y: moved.y + (moved.h - moved.w / aspect) / 2 }, aspect) : auto);
  const px = $derived(width ? view.w / width : 1); // map units per pixel
  const marks = $derived(nodeMarks(nodes, 20 * px));
  const dots = $derived(clusters(clients, marks, 17 * px));
  const lines = $derived(links(dots, marks));

  let detail = $state.raw(null);
  const close = $derived(width > 0 && px < 0.17);
  $effect(() => {
    if (close && !detail) loadDetail().then((d) => (detail = d), () => {}); // without it: the simple outlines
  });
  const land = $derived(close && detail ? { dots: dotsIn(detail.bits, view, 9 * px), borders: visibleRings(detail.rings, view), scale: detail.scale } : { ...shape, scale: 10 });
  const pin = $derived(mark ? project(mark.lat, mark.lon) : null);

  export const showAll = () => (moved = null);
  export const showWorld = () => (moved = worldView(aspect));
  const zoom = (f) => (moved = zoomView(view, f, aspect));

  let el = $state();
  const at = (x, y) => {
    const r = el.getBoundingClientRect();
    return { x: view.x + (x - r.left) * px, y: view.y + (y - r.top) * px };
  };
  // Fingers and the mouse: one moves the map, two zoom it.
  const held = new Map();
  let dragged = false;
  function down(e) {
    if (e.button) return;
    held.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (held.size === 1) dragged = false;
  }
  function move(e) {
    const p = held.get(e.pointerId);
    if (!p) return;
    const dx = e.clientX - p.x, dy = e.clientY - p.y;
    if (!dragged && held.size === 1 && Math.hypot(dx, dy) < 5) return;
    if (!dragged) el.setPointerCapture(e.pointerId);
    dragged = true;
    if (held.size === 1) moved = clampView({ ...view, x: view.x - dx * px, y: view.y - dy * px }, aspect);
    else {
      const o = [...held].find(([id]) => id !== e.pointerId)[1];
      const before = Math.hypot(p.x - o.x, p.y - o.y), after = Math.hypot(e.clientX - o.x, e.clientY - o.y);
      if (after > 0 && before > 0) moved = zoomView(view, before / after, aspect, at((e.clientX + o.x) / 2, (e.clientY + o.y) / 2));
    }
    held.set(e.pointerId, { x: e.clientX, y: e.clientY });
  }
  const up = (e) => held.delete(e.pointerId);
  function click(e) {
    if (dragged) return;
    if (onpick) {
      moved = view; // the map stays where it is
      const p = at(e.clientX, e.clientY);
      const s = unproject(p.x, p.y);
      onpick({ lat: Math.max(-90, Math.min(90, +s.lat.toFixed(3))), lon: Math.max(-180, Math.min(180, +s.lon.toFixed(3))) });
    } else onselect?.(null);
  }
  // Not passive, so the page does not scroll or zoom too.
  $effect(() => {
    const on = (e) => {
      if (!wheel && !e.ctrlKey) return;
      e.preventDefault();
      moved = zoomView(view, Math.exp(Math.max(-60, Math.min(60, e.deltaY)) * 0.008), aspect, at(e.clientX, e.clientY));
    };
    el?.addEventListener('wheel', on, { passive: false });
    return () => el?.removeEventListener('wheel', on);
  });
  const pick = (e, d) => {
    e.stopPropagation();
    if (!dragged) onselect?.(d);
  };
  const words = (d) => (d.clients.length === 1 ? `${titleOf(d.clients[0])}, ${d.online ? 'online' : d.tone === 'blocked' ? 'blocked, tries to connect' : d.tone === 'past' ? 'earlier' : 'offline'}` : `${d.clients.length} ${noun}, ${d.online} online`);
  const isChosen = (d) => !!selected && d.clients.some((c) => `${c.server}/${c.name}` === selected);
  const zoomed = $derived(moved !== null);
</script>

<div class="map" class:picking={!!onpick} bind:clientWidth={width} bind:clientHeight={height}>
  <!-- On its own, so that the moving lines do not draw the land again each time. -->
  <svg class="earth" aria-hidden="true" viewBox="{view.x} {view.y} {view.w} {view.h}" preserveAspectRatio="none">
    <path class="borders" d={land.borders} transform="scale({1 / land.scale})" />
    <path class="land" d={land.dots} stroke-width={Math.min(0.72, 2.4 * px)} />
  </svg>
  <!-- The dots are buttons; what a click elsewhere does can also be typed (LocationDialog). -->
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
  <svg bind:this={el} role="group" aria-label={label} viewBox="{view.x} {view.y} {view.w} {view.h}" preserveAspectRatio="none"
    onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up} onclick={click}>
    {#each lines as l (l.key)}
      <path class="line" class:on={l.on} class:blocked={l.blocked} class:past={l.past && !l.on} d={l.d} />
      {#if l.on}<path class="flow" d={l.d} />{/if}
    {/each}
    {#each marks as m (m.key)}
      <g class="node" class:down={m.down} transform="translate({m.x} {m.y}) scale({px})">
        <title>{m.nodes.map((n) => `Node ${n.name}${n.spot.place ? `, ${n.spot.place}` : ''}${n.error ? ': does not answer' : ''}`).join('\n')}</title>
        <circle class="halo" r="15" />
        <path d="M0-8 7-4V4L0 8-7 4V-4Z" />
        <text y="-13">{m.nodes.map((n) => n.name).join(' · ')}</text>
      </g>
    {/each}
    {#each dots as d (d.key)}
      <g class="dot {d.tone}" class:selected={isChosen(d)} transform="translate({d.x} {d.y}) scale({px})" role="button" tabindex="0" aria-label={words(d)}
        onclick={(e) => pick(e, d)} onkeydown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), onselect?.(d))}>
        <title>{words(d)}</title>
        <circle class="hit" r="14" />
        {#if d.tone !== 'off' && d.tone !== 'past'}<circle class="pulse" r="6" />{/if}
        <circle class="core" r={d.n > 1 ? 9 : d.tone === 'blocked' ? 8 : 5} />
        {#if d.n > 1}<text y="3.5">{d.n}</text>{:else if d.tone === 'blocked'}<path class="cross" d="M-3-3 3 3M3-3-3 3" />{/if}
      </g>
    {/each}
    {#if pin}<g class="pin" transform="translate({pin.x} {pin.y}) scale({px})"><circle r="11" /><path d="M-17 0h10M7 0h10M0-17v10M0 7v10" /><circle class="mid" r="2.5" /></g>{/if}
  </svg>
  <div class="zoom">
    <button type="button" aria-label="Zoom in" title="Zoom in" onclick={() => zoom(0.6)}>+</button>
    <button type="button" aria-label="Zoom out" title="Zoom out" onclick={() => zoom(1 / 0.6)}>−</button>
    {#if zoomed}<button type="button" class="word" onclick={showAll}>Reset</button>{:else if !onpick}<button type="button" class="word" onclick={showWorld}>World</button>{/if}
  </div>
  {@render children?.()}
</div>

<style>
  .map {
    position: relative;
    width: 100%;
    height: 100%;
    overflow: hidden;
    background: radial-gradient(ellipse at 50% 35%, var(--map-glow), var(--map-bg) 75%);
    color: var(--map-ink);
  }
  .earth { position: absolute; inset: 0; width: 100%; height: 100%; will-change: transform; }
  svg:not(.earth) { position: relative; display: block; width: 100%; height: 100%; cursor: grab; touch-action: pan-y pinch-zoom; user-select: none; -webkit-user-select: none; }
  svg:not(.earth):active { cursor: grabbing; }
  .picking svg:not(.earth) { cursor: crosshair; touch-action: none; }
  .land { fill: none; stroke: var(--map-land); stroke-linecap: round; }
  .borders { fill: var(--map-country); fill-opacity: 0.45; stroke: var(--map-border); stroke-width: 0.7; vector-effect: non-scaling-stroke; }
  .line, .flow { fill: none; vector-effect: non-scaling-stroke; pointer-events: none; }
  .line { stroke: var(--map-bad); stroke-opacity: 0.4; stroke-width: 1; stroke-dasharray: 2 5; }
  .line.on { stroke: var(--map-ok); stroke-opacity: 0.3; stroke-width: 1.2; stroke-dasharray: none; }
  .line.blocked { stroke: var(--map-blocked); stroke-opacity: 0.8; }
  .line.past { stroke: var(--map-past); }
  .flow { stroke: var(--map-ok); stroke-width: 2; stroke-linecap: round; stroke-dasharray: 10 70; animation: flow 2.4s linear infinite; }
  @keyframes flow { from { stroke-dashoffset: 80; } to { stroke-dashoffset: 0; } }

  text { font: 600 11px var(--font); text-anchor: middle; pointer-events: none; }
  .node path { fill: var(--map-node-fill); stroke: var(--map-node); stroke-width: 2; }
  .node text { fill: var(--map-node-ink); paint-order: stroke; stroke: var(--map-bg); stroke-width: 3px; }
  .node .halo { fill: var(--map-node); opacity: 0.14; }
  .node.down path { stroke: var(--map-bad); }
  .dot { cursor: pointer; --c: var(--map-off); outline: none; }
  .dot.ok { --c: var(--map-ok); }
  .dot.bad { --c: var(--map-bad); }
  .dot.blocked { --c: var(--map-blocked); }
  .dot .cross { stroke: var(--map-dot-ink); stroke-width: 2; stroke-linecap: round; }
  .dot.past { --c: var(--map-past); }
  .dot .hit { fill: transparent; }
  .dot .core { fill: var(--c); stroke: var(--map-bg); stroke-width: 1.5; }
  .dot.off .core { opacity: 0.8; }
  .dot text { fill: var(--map-dot-ink); }
  .dot .pulse { fill: none; stroke: var(--c); stroke-width: 1.5; animation: pulse 2.6s ease-out infinite; }
  .dot.selected .core, .dot:focus-visible .core { stroke: var(--map-ink); stroke-width: 2; }
  @keyframes pulse { from { r: 6px; opacity: 0.9; } to { r: 20px; opacity: 0; } }
  .pin circle, .pin path { fill: none; stroke: var(--map-past); stroke-width: 2; }
  .pin .mid { fill: var(--map-past); stroke: none; }

  .zoom { position: absolute; top: var(--space-3); right: var(--space-3); display: flex; gap: 4px; }
  .zoom button { min-width: 30px; height: 30px; padding: 0 9px; border: 1px solid var(--map-line); border-radius: var(--radius-s); background: var(--map-button); color: var(--map-ink); font: inherit; font-weight: 500; line-height: 1; cursor: pointer; }
  .zoom button:hover { border-color: var(--map-node); }
  .zoom .word { font-size: var(--step--1); }

  @media (prefers-reduced-motion: reduce) {
    .flow { animation: none; stroke-dasharray: none; stroke-width: 1.2; }
    .dot .pulse { animation: none; opacity: 0.4; r: 10px; }
  }
</style>

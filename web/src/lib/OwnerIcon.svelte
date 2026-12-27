<script>
  // A person or a house.
  let { kind = 'person', size = 18 } = $props();
  const d = { person: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21c0-4 3.6-6.5 8-6.5s8 2.5 8 6.5', place: 'M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z' };
</script>

<svg viewBox="0 0 24 24" width={size} height={size} aria-hidden="true"><path d={d[kind]} fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>

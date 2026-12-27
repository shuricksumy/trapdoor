<script>
  // A person, a house or a device.
  let { kind = 'person', size = 18 } = $props();
  const d = {
    person: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21c0-4 3.6-6.5 8-6.5s8 2.5 8 6.5',
    place: 'M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z',
    device: 'M3 5h13v5M3 5v10h9M1.5 19H12M15 10h6v11h-6zM18 18h.01',
  };
</script>

<svg viewBox="0 0 24 24" width={size} height={size} aria-hidden="true"><path d={d[kind]} fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>

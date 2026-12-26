/** Poll fn every ms while the page is visible; returns a stop function. */
export function poll(fn, ms) {
  let timer;
  let stopped = false;
  const tick = async () => {
    if (document.visibilityState === 'visible') {
      try {
        await fn();
      } catch {
        /* the caller shows its own error state */
      }
    }
    // Stopped while fn was waiting for an answer: do not start over.
    if (!stopped) timer = setTimeout(tick, ms);
  };
  tick();
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}

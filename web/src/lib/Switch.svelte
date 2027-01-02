<script>
  // An on / off switch. onchange(on) is asked first when it is given.
  let { on = $bindable(false), label, disabled = false, onchange, text = true } = $props();
  const click = () => (onchange ? onchange(!on) : (on = !on));
</script>

<button type="button" class={{ switch: true, on }} role="switch" aria-checked={on} aria-label={label} {disabled} onclick={click}><i></i>{#if text}{on ? 'On' : 'Off'}{/if}</button>

<style>
  .switch { display: inline-flex; align-items: center; gap: var(--space-2); padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
  .switch:disabled { cursor: default; opacity: 0.6; }
  i { position: relative; flex: none; width: 36px; height: 20px; border-radius: 10px; background: var(--ink-3); transition: background 0.15s; }
  i::after { content: ''; position: absolute; top: 2px; left: 2px; width: 16px; height: 16px; border-radius: 50%; background: var(--surface); transition: transform 0.15s; }
  .on i { background: var(--ok); }
  .on i::after { transform: translateX(16px); }
</style>

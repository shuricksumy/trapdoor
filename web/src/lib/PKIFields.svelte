<script>
  // The certificate settings form (lifetimes, name fields), used by the setup
  // wizard and the Server page. s is bound; serverDays only in the setup.
  import { NAME_FIELDS, LIMITS, span, endDate, subjectPreview, check } from './pkiSettings.js';

  let { s = $bindable(), serverDays = $bindable(undefined), caEditable = false, caEnd = null, inFile = null, saved = null, problems = $bindable([]) } = $props();

  const fmt = (d) => d.toLocaleDateString([], { dateStyle: 'medium' });
  const result = $derived(check(s, { ca: caEditable ? { days: s.ca_days } : { end: caEnd }, serverDays }));
  $effect(() => {
    problems = result.errors;
  });
  // where a saved value comes from, on the Server page (not while it is changed)
  const from = (k) => (inFile && saved && String(s[k]) === String(saved[k]) ? (inFile[k] ? 'from the vars file' : 'built-in default') : '');
  const hint = (k, days) => [span(days), from(k)].filter(Boolean).join(' · ');
  const cap = (t) => (t ? t[0].toUpperCase() + t.slice(1) : '');
</script>

<div class="grid">
  <label class="field">
    <span>CA valid for (days)</span>
    <input type="number" min={LIMITS.ca_days[0]} max={LIMITS.ca_days[1]} bind:value={s.ca_days} disabled={!caEditable} />
    <span class="hint">
      {#if caEditable}{span(s.ca_days)}: until {fmt(endDate(s.ca_days))}. Cannot be changed later without a new CA and new profiles for every device.
      {:else if caEnd}The CA is valid until {fmt(caEnd)}; that cannot change.
      {:else}Set when the CA is created.{/if}
    </span>
  </label>
  {#if serverDays !== undefined}
    <label class="field">
      <span>Server certificate valid for (days)</span>
      <input type="number" min={LIMITS.server_cert_days[0]} max={LIMITS.server_cert_days[1]} bind:value={serverDays} />
      <span class="hint">{span(serverDays)}. Renew it on the Clients page before it ends.</span>
    </label>
  {/if}
  <label class="field">
    <span>Client certificates valid for (days)</span>
    <input type="number" min={LIMITS.cert_days[0]} max={LIMITS.cert_days[1]} bind:value={s.cert_days} />
    <span class="hint">{hint('cert_days', s.cert_days)}. The default for new and renewed certificates; each one can still get its own.</span>
  </label>
  <label class="field">
    <span>CRL valid for (days)</span>
    <input type="number" min={LIMITS.crl_days[0]} max={LIMITS.crl_days[1]} bind:value={s.crl_days} />
    <span class="hint">{hint('crl_days', s.crl_days)}. The list of revoked certificates; trapdoor renews it 30 days before it ends.</span>
  </label>
</div>

<label class="field">
  <span>Names in certificates</span>
  <select bind:value={s.dn}>
    <option value="cn_only">Client name only (recommended)</option>
    <option value="org">Client name and organization</option>
  </select>
  <span class="hint">{from('dn') ? `${cap(from('dn'))}. ` : ''}New certificates get <span class="mono">{subjectPreview(s)}</span>. OpenVPN only uses the client name.</span>
</label>

{#if s.dn === 'org'}
  <div class="grid">
    {#each NAME_FIELDS as [k, label, placeholder, max] (k)}
      <label class="field">
        <span>{label}</span>
        <input bind:value={s[k]} {placeholder} maxlength={max} autocomplete="off" spellcheck="false" />
      </label>
    {/each}
  </div>
{/if}

{#if result.errors.length || result.warnings.length}
  <ul class="notes">
    {#each result.errors as e (e)}<li class="bad">{e}</li>{/each}
    {#each result.warnings as w (w)}<li class="warn">{w}</li>{/each}
  </ul>
{/if}

<style>
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: var(--space-3); margin-bottom: var(--space-3); }
  .field { margin-bottom: var(--space-3); }
  .notes { margin: 0; padding-left: var(--space-4); font-size: var(--step--1); }
  .notes .bad { color: var(--bad); }
  .notes .warn { color: var(--warn); }
</style>

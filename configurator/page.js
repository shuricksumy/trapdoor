// The page: reads the form, shows render()'s files and steps. build.mjs puts
// configure.js (defaults, render, newSecrets) and this file into app.js.
/* global TD_TEMPLATES, TD_BUILT, defaults, render, newSecrets, readEnv, publicURL */

(() => {
  const byId = (id) => document.getElementById(id);
  const form = document.getElementById('form');
  const tabs = document.getElementById('tabs');
  const panel = document.getElementById('panel');
  const problems = document.getElementById('problems');
  const rand = (b) => crypto.getRandomValues(b);
  // The first machine (all) and another one (node) have their own secrets,
  // ports and names; what both share (protocol, image tag) stays in the form.
  const OWN = ['ovpnPort', 'ovpn2', 'ovpn2Port', 'ovpn2Proto', 'wg', 'wgPort', 'awg', 'awgPort', 'nat', 'machine', 'node', 'scripts'];
  const fresh = () => ({ all: newSecrets(rand), node: newSecrets(rand) });
  let secrets = fresh();
  let machine = 'all'; // whose values are in the form
  let kept = {}; // the other one's
  let opened = null; // an opened .env: { layout, options }
  let current = 'docker-compose.yml';
  const shown = { tabs: null, panel: null };

  // A sensible default time zone: the browser's own.
  let zone = '';
  try {
    zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (zone) form.elements.tz.value = zone;
  } catch { /* keep UTC */ }
  if (typeof TD_BUILT === 'string') document.getElementById('built').textContent = TD_BUILT;

  function options() {
    const o = { ...defaults(), ...(opened?.layout === machine ? opened.options : {}) };
    for (const k of Object.keys(o)) {
      const el = form.elements[k];
      if (!el) continue;
      if (el instanceof RadioNodeList) o[k] = el.value;
      else if (el.type === 'checkbox') o[k] = el.checked;
      else o[k] = el.value.trim();
    }
    return o;
  }

  function fill(values) {
    for (const [k, v] of Object.entries(values)) {
      const input = form.elements[k];
      if (!input) continue;
      if (input.type === 'checkbox') input.checked = v;
      else input.value = v;
    }
  }

  // Another card or machine was chosen: bring that machine's values into the form.
  function follow() {
    if (form.elements.plan.value === 'one') form.elements.layout.value = 'all';
    const next = form.elements.layout.value;
    if (next === machine) return;
    const now = options();
    const d = defaults();
    kept[machine] = Object.fromEntries(OWN.map((k) => [k, now[k]]));
    fill(kept[next] ?? Object.fromEntries(OWN.map((k) => [k, d[k]])));
    if (next === 'node' && !now.joinUrl) fill({ joinUrl: now.web === 'traefik' && !now.hostname ? now.publicUrl : publicURL(now) });
    machine = next;
  }

  // data-show="key" (checked) or "key=value"; several joined with &.
  function shows(expr, o) {
    return expr.split('&').every((part) => {
      const [k, v] = part.split('=');
      return v === undefined ? Boolean(o[k]) : String(o[k]) === v;
    });
  }

  const el = (tag, props = {}, ...kids) => {
    const e = Object.assign(document.createElement(tag), props);
    e.append(...kids.filter((k) => k != null));
    return e;
  };

  function copyButton(text) {
    const b = el('button', { type: 'button', className: 'btn', textContent: 'Copy' });
    b.onclick = async () => {
      try {
        await navigator.clipboard.writeText(text);
        b.textContent = 'Copied';
      } catch {
        b.textContent = 'Select and copy by hand';
      }
      setTimeout(() => (b.textContent = 'Copy'), 1600);
    };
    return b;
  }

  function downloadButton(name, text) {
    const b = el('button', { type: 'button', className: 'btn', textContent: 'Download' });
    b.onclick = () => {
      const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
      const a = el('a', { href: url, download: name });
      document.body.append(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    };
    return b;
  }

  function update() {
    follow();
    const o = options();
    const view = { ...o, several: o.plan !== 'one', owns: o.layout === 'node' && (o.plan === 'group' || o.ownFiles), joins: o.connect === 'out' || o.join };
    for (const n of document.querySelectorAll('[data-show]')) n.hidden = !shows(n.dataset.show, view);
    for (const n of document.querySelectorAll('[data-machine]')) n.classList.toggle('now', n.dataset.machine === machine);
    // New secrets would lock out what is running.
    const isOpened = opened?.layout === machine;
    byId('opened').hidden = !isOpened;
    byId('renew').hidden = isOpened;
    const r = render(o, TD_TEMPLATES, secrets[machine]);
    for (const n of document.querySelectorAll('[data-err]')) {
      const msg = r.errors[n.dataset.err];
      n.textContent = msg ?? '';
      const input = form.elements[n.dataset.err];
      if (input && !(input instanceof RadioNodeList)) input.toggleAttribute('aria-invalid', Boolean(msg));
    }
    const bad = Object.keys(r.errors).length > 0;
    problems.hidden = !bad;
    const names = bad ? [] : [...r.files.map((f) => f.name), 'Next steps'];
    if (names.length && !names.includes(current)) current = names[0];

    // Only touch the DOM when something changed: leaving a field fires
    // "change", and replacing the tab under the pointer would eat the click.
    const tabKey = names.join('|') + '#' + current;
    if (tabKey !== shown.tabs) {
      shown.tabs = tabKey;
      tabs.replaceChildren();
      for (const n of names) {
        const t = el('button', { type: 'button', role: 'tab', className: 'tab', textContent: n });
        t.setAttribute('aria-selected', String(n === current));
        t.onclick = () => { current = n; update(); };
        tabs.append(t);
      }
    }
    const f = r.files.find((x) => x.name === current);
    const panelKey = bad ? '' : current + '\0' + (f ? f.text : JSON.stringify(r.steps));
    if (panelKey === shown.panel) return;
    shown.panel = panelKey;
    panel.replaceChildren();
    if (bad) return;

    if (!f) {
      const list = el('ol', { className: 'steps' });
      for (const [what, cmd] of r.steps) {
        if (what === null) {
          list.lastChild?.append(el('div', { className: 'cmd' }, el('code', { textContent: cmd }), copyButton(cmd)));
          continue;
        }
        list.append(el('li', {}, el('p', { textContent: what }), cmd ? el('div', { className: 'cmd' }, el('code', { textContent: cmd }), copyButton(cmd)) : null));
      }
      panel.append(list);
      return;
    }
    panel.append(
      el('div', { className: 'file-bar' },
        el('span', { className: 'fname', textContent: f.name }),
        f.name === '.env' ? el('small', { textContent: 'Holds secrets. Some browsers save it as “env” or “env.txt”: rename it to .env.' }) : null,
        el('span', { className: 'grow' }),
        copyButton(f.text),
        downloadButton(f.name, f.text)),
      el('pre', { className: 'code', tabIndex: 0 }, el('code', { textContent: f.text })),
    );
  }

  for (const p of form.elements.plan) p.addEventListener('change', update); // outside the form element
  form.addEventListener('input', update);
  form.addEventListener('change', update);
  form.addEventListener('submit', (e) => e.preventDefault());

  // An existing .env: fills the form, keeps its secrets.
  function openEnv(text) {
    const r = readEnv(text, newSecrets(rand));
    byId('env-err').textContent = r.error ?? '';
    if (r.error) return;
    const { plan, layout } = r.options;
    // A group or several machines chosen before opening the file stays chosen.
    if (plan === 'one' || form.elements.plan.value === 'group') r.options.plan = form.elements.plan.value;
    opened = { layout, options: r.options };
    secrets = { ...fresh(), [layout]: r.secrets };
    machine = layout;
    kept = {};
    fill(r.options);
    byId('env-text').value = '';
    byId('env-file').value = '';
    byId('env-notes').replaceChildren(...r.notes.map((n) => el('li', { textContent: n })));
    byId('open').hidden = true;
    update();
  }
  byId('env-read').onclick = () => openEnv(byId('env-text').value);
  byId('env-file').onchange = async (e) => {
    const f = e.target.files[0];
    if (!f) return;
    if (f.size > 100_000) byId('env-err').textContent = 'This file is too big for a .env.';
    else openEnv(await f.text());
  };
  byId('env-reset').onclick = () => {
    opened = null;
    secrets = fresh();
    kept = {};
    machine = 'all';
    form.reset();
    if (zone) form.elements.tz.value = zone;
    byId('open').hidden = false;
    update();
  };

  document.getElementById('renew').onclick = () => { secrets[machine] = newSecrets(rand); update(); };
  update();
})();

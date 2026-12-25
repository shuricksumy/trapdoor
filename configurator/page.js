// The page: reads the form, shows render()'s files and steps. build.mjs puts
// configure.js (defaults, render, newSecrets) and this file into app.js.
/* global TD_TEMPLATES, TD_BUILT, defaults, render, newSecrets */

(() => {
  const form = document.getElementById('form');
  const tabs = document.getElementById('tabs');
  const panel = document.getElementById('panel');
  const problems = document.getElementById('problems');
  const rand = (b) => crypto.getRandomValues(b);
  let secrets = newSecrets(rand);
  let current = 'docker-compose.yml';
  const shown = { tabs: null, panel: null };

  // A sensible default time zone: the browser's own.
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (tz) form.elements.tz.value = tz;
  } catch { /* keep UTC */ }
  if (typeof TD_BUILT === 'string') document.getElementById('built').textContent = TD_BUILT;

  function options() {
    const o = defaults();
    for (const k of Object.keys(o)) {
      const el = form.elements[k];
      if (!el) continue;
      if (el instanceof RadioNodeList) o[k] = el.value;
      else if (el.type === 'checkbox') o[k] = el.checked;
      else o[k] = el.value.trim();
    }
    return o;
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
    const o = options();
    for (const n of document.querySelectorAll('[data-show]')) n.hidden = !shows(n.dataset.show, o);
    const r = render(o, TD_TEMPLATES, secrets);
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

  form.addEventListener('input', update);
  form.addEventListener('change', update);
  form.addEventListener('submit', (e) => e.preventDefault());
  document.getElementById('renew').onclick = () => { secrets = newSecrets(rand); update(); };
  update();
})();

// "Check this client": the form's input and how a step looks.

export const MARKS = {
  ok: { mark: '✓', label: 'Fine' },
  warn: { mark: '!', label: 'Worth a look' },
  bad: { mark: '✕', label: 'Problem' },
  info: { mark: 'i', label: 'Note' },
};

const ipv4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;

/** The query for an address (and port) to check, or an error to show. */
export function checkQuery(target, port) {
  const t = (target ?? '').trim();
  const p = String(port ?? '').trim();
  if (!t) return p ? { error: 'A port needs an address.' } : { query: '' };
  if (!ipv4.test(t)) return { error: 'Enter an IPv4 address, like 192.168.1.20.' };
  if (!p) return { query: `?target=${t}` };
  if (!/^\d+$/.test(p) || Number(p) < 1 || Number(p) > 65535) return { error: 'The port is a number from 1 to 65535.' };
  return { query: `?target=${t}&port=${Number(p)}` };
}

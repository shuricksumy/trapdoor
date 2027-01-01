// This web UI's own key and which nodes check it (GET /api/v1/nodes/key;
// web_key of a node is the fingerprint it checks, '' when it does not).

/**
 * What to say about a node: 'current', 'previous' (it still has the key
 * before), 'other' (neither), 'off' (it connects to this web UI without
 * checking), 'away' (no answer now) or '' (nothing to check: the own node, or
 * one that this web UI connects to).
 */
export function keyState(key, n) {
  if (!key || n.own) return '';
  if (n.error) return n.connects ? 'away' : '';
  if (!n.webKey) return n.connects ? 'off' : '';
  if (n.webKey === key.fingerprint) return 'current';
  return n.webKey === key.previous?.fingerprint ? 'previous' : 'other';
}

export const keyBadges = {
  current: { pill: 'ok', label: 'Checks this web UI', title: 'The node checks this web UI’s key before it sends anything.' },
  previous: { pill: 'warn', label: 'Checks the old key', title: 'It works until the old key is ended. Give it the new one.' },
  other: { pill: 'bad', label: 'Expects another key', title: 'It will not connect again: give it this web UI’s key.' },
  off: { pill: 'warn', label: 'Does not check this web UI', title: 'It relies on the HTTPS certificate in front of this web UI only.' },
};

/** The card's headline: { level: 'ok' | 'warn' | 'idle', title, text, count: { current, previous, other, off, away } }. */
export function keySummary(key, nodes) {
  const count = { current: 0, previous: 0, other: 0, off: 0, away: 0 };
  for (const n of nodes) {
    const s = keyState(key, n);
    if (s) count[s]++;
  }
  const answering = count.current + count.previous + count.other + count.off;
  const total = answering + count.away;
  const nodesText = (n) => `${n} ${n === 1 ? 'node' : 'nodes'}`;
  if (!total) return { level: 'idle', title: 'Ready', text: 'No node needs it yet. A node made with “Add a node” checks this key from its first connection.', count };
  if (count.off || count.other) {
    const n = count.off + count.other;
    return { level: 'warn', title: `${nodesText(n)} ${n === 1 ? 'does' : 'do'} not check this web UI`, text: 'Turn the check on at the node below.', count };
  }
  if (count.previous) return { level: 'warn', title: `${nodesText(count.previous)} still ${count.previous === 1 ? 'has' : 'have'} the old key`, text: 'Give them the new one below before you end the old key.', count };
  const away = count.away ? ` ${nodesText(count.away)} not connected now.` : '';
  if (!count.current) return { level: 'idle', title: 'Waiting for the nodes', text: away.trim(), count };
  return { level: 'ok', title: 'Protected', text: `${count.current === 1 ? 'The connected node checks' : count.current === 2 ? 'Both connected nodes check' : `All ${count.current} connected nodes check`} this key before sending anything.${away}`, count };
}

/** sha256:0123… → ['0123', '4567', …] for reading it aloud. */
export const fingerprintGroups = (fp) => (fp ?? '').replace(/^sha256:/, '').match(/.{1,4}/g) ?? [];

/**
 * A picture of the fingerprint, 7 × 7 and the same left and right: another key
 * looks different at a glance. Returns { hue, cells: [[x, y], …] }.
 */
export function keyPicture(fp) {
  const bytes = ((fp ?? '').replace(/^sha256:/, '').match(/../g) ?? []).map((h) => parseInt(h, 16));
  const cells = [];
  for (let i = 0; i < 28 && bytes.length >= 30; i++) {
    if (bytes[i] < 128) continue;
    const x = i % 4;
    const y = Math.floor(i / 4);
    cells.push([x, y]);
    if (x < 3) cells.push([6 - x, y]);
  }
  return { hue: bytes.length >= 30 ? Math.round(((bytes[28] * 256 + bytes[29]) / 65536) * 360) : 0, cells };
}

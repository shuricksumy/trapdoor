// client-template.txt helpers for the Server page.

/**
 * The remotes a template points clients at, as "host port" (or "host"),
 * for the folded header. Comments and inline blocks other than
 * <connection> are skipped.
 */
export function templateRemotes(raw) {
  const out = [];
  let block = '';
  for (let line of (raw || '').split('\n')) {
    line = line.trim();
    if (block) {
      if (line.toLowerCase() === `</${block}>`) block = '';
      else if (block !== 'connection') continue;
    }
    if (!line || line[0] === '#' || line[0] === ';') continue;
    const tag = /^<([a-z0-9-]+)>$/i.exec(line);
    if (tag) {
      block = tag[1].toLowerCase();
      continue;
    }
    const f = line.split(/\s+/);
    if (f[0].toLowerCase() === 'remote' && f[1]) {
      const r = f.slice(1, 3).join(' ');
      if (!out.includes(r)) out.push(r);
    }
  }
  return out;
}

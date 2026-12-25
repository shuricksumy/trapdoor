// What POST /backups/check found in a backup, in words.

const types = { openvpn: 'OpenVPN', wireguard: 'WireGuard', amneziawg: 'AmneziaWG' };

/** "Everything on vps-1, made …" or "Server WireGuard wg0 …". */
export function checkTitle(r) {
  if (r.kind === 'server' && r.server) return `One server: ${r.server.name || r.server.id} (${types[r.server.type] ?? r.server.type})`;
  // In Docker the name is often only the container's id.
  return r.hostname && !/^[0-9a-f]{12}$/.test(r.hostname) ? `Everything, made on ${r.hostname}` : 'Everything';
}

/** A part's name for people. */
export function partName(name) {
  if (name === 'agent') return 'Node with the web UI';
  if (name === 'web') return 'Admins, settings and traffic history';
  if (name === 'server') return 'Its keys, clients and settings';
  return 'Node ' + name.replace(/^hosts\//, '');
}

/** "OpenVPN openvpn, WireGuard wg0", or '' for a part without servers. */
export const partServers = (p) => (p.servers ?? []).map((s) => `${types[s.type] ?? s.type} ${s.id}`).join(', ');

/** How to restore it. */
export const howToRestore = (r) =>
  r.kind === 'server' ? 'Restore it with Add a server → From a backup.' : 'Restore it with trapdoor restore, see the guide.';

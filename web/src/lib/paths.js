// API paths that do not belong to one VPN server, each with everything below
// it. All others are the selected server's: '/certs' is
// '/api/v1/servers/<id>/certs'. paths.test.js compares this with the routes.
const hostPaths = [
  '/admins', '/audit', '/audit.csv', '/auth', '/backup', '/backups', '/client-scripts', '/devices', '/email', '/geo', '/groups',
  '/history/retention', '/hosts', '/locations', '/map', '/node-descriptions', '/nodes', '/owners',
  '/places', '/presence', '/servers', '/status', '/telegram', '/traffic', '/updates',
];

/** Whether an API path ('/audit?limit=5') is for the whole trapdoor, not one server. */
export function isHostPath(path) {
  const p = path.split('?')[0];
  return hostPaths.some((h) => p === h || p.startsWith(h + '/'));
}

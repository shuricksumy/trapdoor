// Every page of the UI in one place: its address, name, menu icon, for which
// servers it is, and its file (loaded when the page is first opened).
//
// type: 'openvpn' or 'wg' (WireGuard, AmneziaWG); none = both.
// menu: in the menu of the selected server, in this order.
// free: does not belong to the selected server.
// admin: not for a read-only account.
const overview = 'M4 4h7v7H4zM13 4h7v4h-7zM13 10h7v10h-7zM4 13h7v7H4z';
const clients = 'M12 3l7 3v5c0 4.5-3 8.5-7 10-4-1.5-7-5.5-7-10V6z';
const server = 'M4 5h16v5H4zM4 14h16v5H4zM8 7.5h.01M8 16.5h.01';

export const pages = [
  { path: '/overview', label: 'Overview', icon: overview, menu: true, type: 'openvpn', load: () => import('../pages/Dashboard.svelte') },
  { path: '/overview', label: 'Overview', icon: overview, menu: true, type: 'wg', load: () => import('../pages/WireGuardOverview.svelte') },
  { path: '/clients', label: 'Clients', icon: clients, menu: true, type: 'openvpn', load: () => import('../pages/Certificates.svelte') },
  { path: '/clients', label: 'Clients', icon: clients, menu: true, type: 'wg', load: () => import('../pages/WireGuardClients.svelte') },
  { path: '/sessions', label: 'Connected', icon: 'M4 12h4l2-5 4 10 2-5h4', menu: true, load: () => import('../pages/Sessions.svelte') },
  { path: '/uptime', label: 'Uptime', icon: 'M3 12h3l2-4 3 8 2-4h3M17 6h4v4M21 6l-4 4M3 19h18', menu: true, load: () => import('../pages/Uptime.svelte') },
  { path: '/statistics', label: 'Traffic', icon: 'M5 20V11M10 20V5M15 20v-7M20 20V8', menu: true, load: () => import('../pages/Statistics.svelte') },
  { path: '/limits', label: 'Limits', icon: 'M4.5 17a8.5 8.5 0 1 1 15 0M12 13l4-4M12 13h.01', menu: true, load: () => import('../pages/Limits.svelte') },
  { path: '/network', label: 'Network', icon: 'M12 3v6M5 21v-4h14v4M12 9a2 2 0 1 0 0 .01M12 11v6M5 17v-2h14v2', menu: true, load: () => import('../pages/Network.svelte') },
  { path: '/access', label: 'Access', icon: 'M7 11V8a5 5 0 0 1 10 0v3M5 11h14v10H5zM12 15v2', menu: true, load: () => import('../pages/Access.svelte') },
  // Tools act on the server's network.
  { path: '/tools', label: 'Tools', icon: 'M14.7 6.3a4 4 0 0 0-5.4 5.2L3 17.8V21h3.2l6.3-6.3a4 4 0 0 0 5.2-5.4l-2.6 2.6-2.4-.6-.6-2.4z', menu: true, admin: true, load: () => import('../pages/Tools.svelte') },
  { path: '/server', label: 'Server', icon: server, menu: true, type: 'openvpn', load: () => import('../pages/Server.svelte') },
  { path: '/server', label: 'Server', icon: server, menu: true, type: 'wg', load: () => import('../pages/WireGuardServer.svelte') },
  { path: '/client', label: 'Client', load: () => import('../pages/Client.svelte') },
  { path: '/setup', label: 'Setup', type: 'openvpn', load: () => import('../pages/Setup.svelte') },

  // On every server at once. Home is only there with more than one server;
  // with one, "/" is that server's Overview.
  { path: '/', label: 'Home', icon: 'M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z', free: true, load: () => import('../pages/Home.svelte') },
  { path: '/people', label: 'People & places', icon: 'M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c0-3.5 2.9-5.5 6.5-5.5s6.5 2 6.5 5.5M16 4.3a3.5 3.5 0 0 1 0 6.4M18 14.9c2.1.7 3.5 2.4 3.5 5.1', free: true, load: () => import('../pages/People.svelte') },
  { path: '/account', label: 'My account', free: true, load: () => import('../pages/Account.svelte') },

  // The Admin area.
  { path: '/servers', label: 'Servers', free: true, area: true, load: () => import('../pages/Servers.svelte') },
  { path: '/servers/new', label: 'Add a server', free: true, area: true, load: () => import('../pages/NewServer.svelte') },
  { path: '/nodes', label: 'Nodes', free: true, area: true, load: () => import('../pages/Nodes.svelte') },
  { path: '/admins', label: 'Admins', free: true, area: true, load: () => import('../pages/Admins.svelte') },
  { path: '/backups', label: 'Backups', free: true, area: true, load: () => import('../pages/Backups.svelte') },
  { path: '/notifications', label: 'Notifications', free: true, area: true, load: () => import('../pages/Notifications.svelte') },
  { path: '/scripts', label: 'Scripts', free: true, area: true, admin: true, load: () => import('../pages/Scripts.svelte') },
  { path: '/audit', label: 'Audit log', free: true, area: true, load: () => import('../pages/Audit.svelte') },
];

/** Addresses of earlier versions → today's. */
export const moved = { '/certificates': '/clients', '/hosts': '/nodes' };

const home = pages.find((p) => p.path === '/');
const people = pages.find((p) => p.path === '/people');

const allowed = (p, { wg, readOnly }) => (!p.type || p.type === (wg ? 'wg' : 'openvpn')) && !(p.admin && readOnly);

/** The selected server's menu. o: { wg, readOnly } */
export const serverMenu = (o) => pages.filter((p) => p.menu && allowed(p, o));

/** The menu above it: what spans every server. */
export const topMenu = (multi) => (multi ? [home, people] : [people]);

/** The page at an address; the server's Overview when there is none. o: { wg, readOnly, multi } */
export function pageAt(path, o) {
  const p = pages.find((x) => x.path === (moved[path] ?? path) && allowed(x, o));
  return p && (p !== home || o.multi) ? p : serverMenu(o)[0];
}

/** Whether menu entry p is the one to mark while page `now` is open. */
export const isMarked = (p, now) => p === now || (p.path === '/clients' && now.path === '/client');

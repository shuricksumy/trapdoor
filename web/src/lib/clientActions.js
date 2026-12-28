// What the Clients page and a client's own page can do with an OpenVPN
// client right away (after asking, where it matters: CertConfirm.svelte).
import { api } from './api.js';
import { servers, toast } from './state.svelte.js';

/** Run an action; true when it worked. Says how it went either way. */
export async function certAction(kind, name) {
  const at = `/certs/${encodeURIComponent(name)}`;
  const calls = {
    revoke: ['POST', `${at}/revoke`, `Blocked ${name} and disconnected it.`],
    unrevoke: ['POST', `${at}/unrevoke`, `Unblocked ${name}.`],
    renew: ['POST', `${at}/renew`, `Renewed ${name}. Send the new profile to the device.`],
    delete: ['DELETE', at, `Deleted ${name}.`],
    disconnect: ['DELETE', `${at}/sessions`, `Disconnected ${name}.`],
  };
  const [method, path, done] = calls[kind];
  try {
    await api(path, { method });
    toast(done);
    return true;
  } catch (err) {
    toast(err.message, 'bad');
    return false;
  }
}

/** Turn a client's online / offline messages on or off; true when it worked. */
export async function setNotify(name, on) {
  try {
    await api(`/notify/${encodeURIComponent(name)}`, { method: 'PUT', body: { on } });
    toast(on ? 'Online / offline messages on.' : 'Online / offline messages off.');
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  }
}

/** Block (disable), unblock (enable) or delete a WireGuard / AmneziaWG client; true when it worked. */
export async function peerAction(name, kind) {
  const at = `/peers/${encodeURIComponent(name)}`;
  try {
    if (kind === 'delete') await api(at, { method: 'DELETE' });
    else await api(at, { method: 'PUT', body: { disabled: kind === 'disable' } });
    toast({ delete: `Deleted ${name}.`, disable: `Blocked ${name} and disconnected it.`, enable: `Unblocked ${name}.` }[kind]);
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  }
}

/** What the list shows besides the clients: { uptime, month } for clientRows, without a part that cannot be read. */
export async function loadUsage() {
  const [up, stats] = await Promise.allSettled([api('/history/uptime?range=30d'), api('/stats?preset=this_month')]);
  return { ...(up.value && { uptime: up.value.clients }), ...(stats.value && { month: stats.value.users }) };
}

/** Change a client's note and / or always-on mark ({ note, always_on }); the new values, or null. */
export async function setInfo(name, body, done) {
  try {
    const r = await api(`/client-info/${encodeURIComponent(name)}`, { method: 'PUT', body });
    toast(done);
    return r;
  } catch (e) {
    toast(e.message, 'bad');
    return null;
  }
}

/** Whom the selected server's clients belong to: name → { id, kind, name }. */
export const loadOwners = () => api(`/servers/${encodeURIComponent(servers.current || 'openvpn')}/owners`);

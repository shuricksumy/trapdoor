// Changes to people, places and devices, with a message how it went.
// A target: { type: 'owner' | 'device', id, name }.
import { api } from './api.js';
import { navigate, selectServer, toast } from './state.svelte.js';
import { newClientPage } from './owners.js';

const keys = (list) => list.map(({ server, name }) => ({ server, name }));
const at = (type, id) => `/${type === 'device' ? 'devices' : 'owners'}/${id}/clients`;

/** Put connections on a device, or give them to a person or place directly; true when it worked. */
export async function assign(target, clients, { alwaysOn = false } = {}) {
  try {
    await api(at(target.type, target.id), { method: 'POST', body: { add: keys(clients), always_on: alwaysOn } });
    const what = clients.length === 1 ? 'The connection' : `${clients.length} connections`;
    toast(target.type === 'device' ? `${what} ${clients.length === 1 ? 'is' : 'are'} on ${target.name} now.` : `${what} ${clients.length === 1 ? 'belongs' : 'belong'} to ${target.name} now.`);
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  }
}

/** Take connections away; they stay as they are and keep working. */
export async function unassign(target, clients) {
  try {
    await api(at(target.type, target.id), { method: 'POST', body: { remove: keys(clients) } });
    toast('Unassigned. It keeps working and belongs to nobody now.');
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  }
}

/** Open "New client" on a server, for a device. */
export function addClientFor(server, device, owner) {
  selectServer(server.id);
  navigate(newClientPage(device, owner));
}

/** What addClientFor() asks the Clients page: { id, name, client }, or null. */
export function wantedDevice(query) {
  const id = Number(query.get('device'));
  return id ? { type: 'device', id, name: query.get('for') || 'the device', client: query.get('new') ?? '' } : null;
}

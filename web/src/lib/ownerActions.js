// Changes to people and places, with a message how it went.
import { api } from './api.js';
import { toast } from './state.svelte.js';

const keys = (list) => list.map(({ server, name }) => ({ server, name }));

/** Give connections to a person or place (also from another one); true when it worked. */
export async function assign(owner, clients, { alwaysOn = false } = {}) {
  try {
    await api(`/owners/${owner.id}/clients`, { method: 'POST', body: { add: keys(clients), always_on: alwaysOn } });
    toast(`${clients.length === 1 ? 'The connection belongs' : `${clients.length} connections belong`} to ${owner.name} now.`);
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  }
}

/** Take connections away; they stay as they are and keep working. */
export async function unassign(owner, clients) {
  try {
    await api(`/owners/${owner.id}/clients`, { method: 'POST', body: { remove: keys(clients) } });
    toast(`No longer ${owner.name}'s. It keeps working.`);
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  }
}

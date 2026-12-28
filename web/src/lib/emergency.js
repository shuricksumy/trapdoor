// Emergency access: one old device that the server refuses is let in for a
// limited time, to install a new profile on it. And the devices that need it:
// back online, but turned away. Plain functions, so they can be tested.
import { relative } from './format.js';

/** Why a device is refused, in a few words for a list (the kinds of attempts.js). */
const WHY = {
  login: 'wrong or missing password',
  revoked: 'its certificate is revoked',
  expired: 'its certificate has expired',
  cipher: 'no cipher in common with the server',
  rejected: "refused by the server's own settings",
};
export const refusedWhy = (r) => (r.kind === 'login' && r.detail === 'missing' ? 'its profile sends no password' : (WHY[r.kind] ?? 'refused by the server'));

/** Why the last attempt failed although emergency access is on. */
const STILL = {
  revoked: 'its certificate is revoked: end this and start again with “Let it in although it is revoked”',
  cert: 'its certificate is from another certificate authority, so it cannot be let in',
  tls: 'it speaks a TLS version or cipher that OpenVPN no longer has',
  timeout: 'the connection did not finish: a firewall or a bad network on its side',
};
export const stillRefused = (kind) => STILL[kind] ?? 'refused';

/** The durations to pick from, in minutes. */
export const DURATIONS = [
  { minutes: 60, label: '1 hour' },
  { minutes: 240, label: '4 hours' },
  { minutes: 1440, label: '24 hours' },
  { minutes: 4320, label: '3 days' },
  { minutes: 10080, label: '7 days' },
];

/** "2 h 5 min", "3 days 4 h", "less than a minute" until the end. */
export function timeLeft(until, now = new Date()) {
  const min = Math.floor((new Date(until) - now) / 60000);
  if (min < 1) return 'less than a minute';
  const d = Math.floor(min / 1440);
  const h = Math.floor((min % 1440) / 60);
  const m = min % 60;
  if (d) return `${d} ${d === 1 ? 'day' : 'days'}${h ? ` ${h} h` : ''}`;
  if (h) return `${h} h${m ? ` ${m} min` : ''}`;
  return `${m} min`;
}

/** What to say about one that is on: { tone, text }. */
export function emergencyText(e) {
  switch (e.state) {
    case 'connected':
      return { tone: 'ok', text: `Connected. Open it at ${e.address} (web page or SSH) and install a new profile, then end this.` };
    case 'starting':
      return { tone: 'warn', text: 'Starting…' };
    case 'error':
      return { tone: 'bad', text: `Not working: ${e.error}.` };
  }
  if (e.refused) return { tone: 'warn', text: `The device tried, but was not let in: ${stillRefused(e.refused)}.` };
  if (!e.from?.length) return { tone: 'warn', text: `Waiting for the device to try. It will be at ${e.address}.` };
  return { tone: 'warn', text: `Waiting for the device to connect from ${e.from.join(', ')}. It will be at ${e.address}.` };
}

/** Every server where it is on: [{ server, e }]. */
export const activeOn = (servers, now = new Date()) =>
  (servers ?? []).filter((s) => s.emergency && new Date(s.emergency.until) > now).map((s) => ({ server: s, e: s.emergency }));

/** Refused clients that need somebody: not the ones revoked on purpose. */
export const stuck = (refused) => (refused ?? []).filter((r) => !r.revoked);

/** Blocked clients whose device tries to connect: somebody has it switched on. */
export const blockedTries = (refused) => (refused ?? []).filter((r) => r.revoked);
/** "12 times, last 5 minutes ago from 203.0.113.5"; r: { count, last, ip }. */
export const triedText = (r, now = Date.now()) => `${r.count > 1 ? `${r.count} times, last ` : ''}${relative(r.last, now)} from ${r.ip}`;

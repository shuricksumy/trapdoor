// How long the connection history is kept (Backups page): the choices, and
// the words for what a shorter limit deletes.

export const KEEP = [
  [0, 'Forever'],
  [30, '30 days'],
  [90, '90 days'],
  [180, '6 months'],
  [365, '1 year'],
  [730, '2 years'],
];

const plural = (n, one, many) => `${n.toLocaleString('en')} ${n === 1 ? one : many}`;

export function keepLabel(days) {
  const hit = KEEP.find(([d]) => d === days);
  return hit ? hit[1] : plural(days, 'day', 'days');
}

// The list, with an own value from the API (e.g. 45) in its place.
export function keepChoices(days) {
  if (KEEP.some(([d]) => d === days)) return KEEP;
  return [...KEEP, [days, keepLabel(days)]].sort((a, b) => (a[0] || -1) - (b[0] || -1)); // Forever first
}

// "2 sessions, 40 hours of traffic and 3 attempt records", or '' for none.
export function deletes(n) {
  if (!n) return '';
  const parts = [
    n.sessions && plural(n.sessions, 'session', 'sessions'),
    n.hours && plural(n.hours, 'hour of traffic', 'hours of traffic'),
    n.attempts && plural(n.attempts, 'attempt record', 'attempt records'),
  ].filter(Boolean);
  if (parts.length < 2) return parts.join('');
  return `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`;
}

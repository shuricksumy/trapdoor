// CRLs of server.conf's crl-verify lines (ServerInfo.crls): which ones to
// flag. Same rule as the Go side (api.CRLInfo.Due): less than a quarter of
// the CRL's lifetime left, at most 14 days ahead.

const DAY = 86400000;
export const CRL_WARN_MAX_DAYS = 14;

export function crlDue(c, now = new Date()) {
  if (!c?.next_update) return false;
  const next = new Date(c.next_update).getTime();
  const max = CRL_WARN_MAX_DAYS * DAY;
  let ahead = c.this_update ? (next - new Date(c.this_update).getTime()) / 4 : max;
  if (ahead > max || ahead <= 0) ahead = max;
  return next < now.getTime() + ahead;
}

// The CRLs to show: due ones and unreadable ones, soonest first.
export function crlAttention(crls, now = new Date()) {
  return (crls ?? [])
    .filter((c) => c.error || crlDue(c, now))
    .sort((a, b) => (a.next_update ? new Date(a.next_update) : 0) - (b.next_update ? new Date(b.next_update) : 0));
}

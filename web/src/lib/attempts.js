// Connection attempts of an OpenVPN server (GET …/attempts): what each kind
// means, in words for the page.

export const KINDS = {
  login: { label: 'Wrong password or code', tone: 'bad', hint: 'The certificate is right, the password or authenticator code is not. Check the client’s two-factor login on the Clients page.' },
  revoked: { label: 'Certificate revoked', tone: 'bad', hint: 'This client was revoked. Restore it, or issue a new certificate and send the new profile.' },
  expired: { label: 'Certificate expired', tone: 'bad', hint: 'Renew the certificate on the Clients page and send the new profile.' },
  cert: { label: 'Certificate not accepted', tone: 'bad', hint: 'The profile belongs to another server or an earlier certificate authority. Send a new profile.' },
  key: { label: 'Wrong TLS key', tone: 'warn', hint: 'An old profile, a profile of another server, or a scanner.' },
  timeout: { label: 'Connection not finished', tone: 'warn', hint: 'The device started to connect, but the answers did not get through: a firewall or bad network on its side, or a scanner.' },
  junk: { label: 'Not OpenVPN', tone: 'off', hint: 'Something else knocked on the port, usually a scanner.' },
  cipher: { label: 'No cipher in common', tone: 'bad', hint: 'The device and the server have no data cipher in common. Update the app on the device, or add its cipher to data-ciphers in server.conf.' },
  tls: { label: 'TLS handshake failed', tone: 'warn', hint: 'An old app, or a profile with tls-cipher or tls-version settings the server does not have.' },
  duplicate: { label: 'Profile used twice', tone: 'warn', hint: 'A second device connected with this client’s profile and pushed the first one out. Give each device its own client.' },
  rejected: { label: 'Turned away by the server', tone: 'bad', hint: 'The certificate is valid, but the server’s own settings refused the client.' },
  source: { label: 'Packets from an unknown address', tone: 'warn', hint: 'The device sent packets from an address that is neither its VPN address nor a network behind it, and the server dropped them. Add that network to the client on the Network page, or set up NAT on the device.' },
};

// Which setting turned a client away (the detail of 'rejected').
export const REJECTED = {
  disable: 'Its client file (ccd) has disable.',
  'client-connect': 'The client-connect script or plugin refused it.',
  'tls-verify': 'The tls-verify script or plugin refused its certificate.',
  'remote-cert-eku': 'The certificate lacks the extended key usage that remote-cert-eku asks for.',
  'remote-cert-ku': 'The certificate lacks the key usage that remote-cert-ku asks for.',
  'remote-cert-tls': 'It is not a client certificate (remote-cert-tls client).',
  'verify-x509-name': 'Its certificate name does not match verify-x509-name.',
  options: 'Its DCO or compression options are not allowed.',
};

export const kind = (a) => {
  const k = KINDS[a.kind] ?? { label: a.kind, tone: 'off', hint: '' };
  // the server's own problem, not the client's
  if (a.kind === 'cert' && a.detail === 'CRL has expired') {
    return { ...k, label: 'Revocation list expired', hint: 'OpenVPN rejects every client until the CRL is renewed.' };
  }
  const said = {
    cipher: (d) => `The device offers ${d}.`,
    tls: (d) => `OpenSSL says: ${d}.`,
    source: (d) => `Sent from ${d}.`,
    login: (d) => (d === 'missing' ? 'The profile sends no password at all: it is from before the server asked for one.' : ''),
    rejected: (d) => REJECTED[d],
  }[a.kind];
  const more = said && a.detail ? said(a.detail) : '';
  if (more) return { ...k, hint: `${k.hint} ${more}` };
  return k;
};

/** Attempts with a client's name, and those of unknown devices (mostly scanners). */
export function split(failed) {
  const known = [];
  const unknown = [];
  for (const a of failed ?? []) (a.name ? known : unknown).push(a);
  return { known, unknown };
}

export const times = (n) => (n === 1 ? 'once' : `${n.toLocaleString('en')} times`);

/** A reconnect loop still going: connected in the last 10 minutes. */
export const looping = (l, now = new Date()) => now - new Date(l.last) < 600000;

/** Why a client reconnects again and again. */
export const loopHint = (l) =>
  l.ips?.length > 1
    ? 'From several addresses: its profile is probably used on more than one device, which push each other out. Give each device its own client.'
    : 'Its profile may be used on two devices in the same network, which push each other out, or its connection keeps breaking.';

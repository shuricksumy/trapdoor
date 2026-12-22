// Certificate settings of an OpenVPN server's PKI (<pki>/vars, easyrsa's
// format): lifetimes and the name fields of new certificates. The agent
// checks everything again; this is for the form.

export const LIMITS = { ca_days: [1, 30 * 365], cert_days: [1, 3650], server_cert_days: [1, 3650], crl_days: [40, 3650] };

export const NAME_FIELDS = [
  ['country', 'Country', 'US', 2],
  ['province', 'State or province', '', 64],
  ['city', 'City', '', 64],
  ['org', 'Organization', '', 64],
  ['ou', 'Organizational unit', '', 64],
  ['email', 'Email', '', 64],
];

const DAY = 24 * 3600 * 1000;

// "825 days, about 2.3 years" / "90 days"
export function span(days) {
  const n = Number(days);
  if (!Number.isFinite(n) || n <= 0) return '';
  if (n < 365) return `${n} day${n === 1 ? '' : 's'}`;
  const y = Math.round((n / 365) * 10) / 10;
  return `${n} days, about ${y} year${y === 1 ? '' : 's'}`;
}

export function endDate(days, from = new Date()) {
  return new Date(from.getTime() + Number(days) * DAY);
}

// The subject a client certificate named cn gets, as in index.txt.
export function subjectPreview(s, cn = 'alice') {
  if (s?.dn !== 'org') return `/CN=${cn}`;
  const parts = [
    ['C', (s.country ?? '').toUpperCase()],
    ['ST', s.province],
    ['L', s.city],
    ['O', s.org],
    ['OU', s.ou],
  ];
  let out = parts.filter(([, v]) => v).map(([k, v]) => `/${k}=${v}`).join('');
  out += `/CN=${cn}`;
  if (s.email) out += `/emailAddress=${s.email}`;
  return out;
}

const UNSAFE = /[/\\"'$`\u0000-\u001f\u007f]/;

// Problems of the form. errors block saving; warnings are worth knowing.
// ca: { days } for a CA still to be created, or { end: Date } for an
// existing one. serverDays: the server certificate (setup only).
export function check(s, { ca = {}, serverDays, now = new Date() } = {}) {
  const errors = [];
  const warnings = [];
  const days = { ca_days: 'The CA lifetime', cert_days: 'The client certificate lifetime', crl_days: 'The CRL lifetime', server_cert_days: 'The server certificate lifetime' };
  const values = { ...s, server_cert_days: serverDays };
  for (const [k, label] of Object.entries(days)) {
    if (k === 'ca_days' && !ca.days) continue;
    if (k === 'server_cert_days' && serverDays === undefined) continue;
    const v = Number(values[k]);
    const [lo, hi] = LIMITS[k];
    if (!Number.isInteger(v) || v < lo || v > hi) errors.push(`${label} must be ${lo} to ${hi} days.`);
  }
  if (s.dn === 'org') {
    if (s.country && !/^[A-Za-z]{2}$/.test(s.country)) errors.push('The country must be a two-letter code, e.g. US.');
    for (const [k, label] of NAME_FIELDS) {
      const v = s[k] ?? '';
      if (v.length > 64) errors.push(`${label} is longer than 64 characters.`);
      else if (UNSAFE.test(v)) errors.push(`${label} must not contain / \\ " ' $ \` or control characters.`);
    }
    if (s.email && !s.email.includes('@')) errors.push('The email must be an address.');
    if (!NAME_FIELDS.some(([k]) => s[k])) warnings.push('No organization fields are filled in: certificates get the name only.');
  }
  if (ca.days) {
    for (const [k, label] of [['cert_days', 'Client certificates'], ['server_cert_days', 'The server certificate']]) {
      if (Number(values[k]) > Number(ca.days)) errors.push(`${label} cannot be valid longer than the CA (${ca.days} days).`);
    }
  } else if (ca.end) {
    const end = endDate(s.cert_days, now);
    if (end > ca.end) warnings.push(`New certificates end with the CA, on ${ca.end.toLocaleDateString([], { dateStyle: 'medium' })}, not later.`);
  }
  return { errors, warnings };
}

// The body to save: numbers as numbers, trimmed text; name fields only in org mode.
export function body(s) {
  const out = { ca_days: Number(s.ca_days) || 0, cert_days: Number(s.cert_days) || 0, crl_days: Number(s.crl_days) || 0, dn: s.dn || 'cn_only' };
  for (const [k] of NAME_FIELDS) out[k] = (s[k] ?? '').trim();
  if (out.country) out.country = out.country.toUpperCase();
  return out;
}

// One line for the folded section.
export function summary(s) {
  if (!s) return '';
  const name = s.dn === 'org' ? (s.org ? `name and ${s.org}` : 'name and organization') : 'name only';
  return `certificates ${s.cert_days} days · CRL ${s.crl_days} days · ${name}`;
}

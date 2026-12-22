import { test } from 'node:test';
import assert from 'node:assert/strict';
import { span, endDate, subjectPreview, check, body, summary } from './pkiSettings.js';

const base = { ca_days: 3650, cert_days: 825, crl_days: 3650, dn: 'cn_only', country: '', province: '', city: '', org: '', ou: '', email: '' };

test('span and end date', () => {
  assert.equal(span(90), '90 days');
  assert.equal(span(1), '1 day');
  assert.equal(span(825), '825 days, about 2.3 years');
  assert.equal(span(3650), '3650 days, about 10 years');
  assert.equal(span(''), '');
  assert.equal(endDate(2, new Date('2026-01-01T00:00:00Z')).toISOString(), '2026-01-03T00:00:00.000Z');
});

test('subject preview follows easyrsa: C, ST, L, O, OU, CN, emailAddress', () => {
  assert.equal(subjectPreview(base), '/CN=alice');
  assert.equal(subjectPreview({ ...base, dn: 'org', country: 'us', org: 'Example Ltd', email: 'pki@example.com' }, 'bob'), '/C=US/O=Example Ltd/CN=bob/emailAddress=pki@example.com');
});

test('check: limits, name fields, certificates against the CA', () => {
  assert.deepEqual(check(base, { ca: { days: 3650 }, serverDays: 825 }), { errors: [], warnings: [] });
  assert.match(check({ ...base, crl_days: 10 }).errors[0], /CRL lifetime must be 40 to 3650/);
  assert.match(check({ ...base, cert_days: 'x' }).errors[0], /client certificate lifetime/);
  assert.match(check({ ...base, ca_days: 20000 }, { ca: { days: 20000 } }).errors[0], /CA lifetime must be 1 to 10950/);
  // the CA lifetime is not checked once the CA exists
  assert.deepEqual(check({ ...base, ca_days: 0 }).errors, []);

  const org = { ...base, dn: 'org' };
  assert.match(check(org).warnings[0], /No organization fields/);
  assert.match(check({ ...org, country: 'USA' }).errors[0], /two-letter/);
  assert.match(check({ ...org, org: 'a/CN=b' }).errors[0], /Organization must not contain/);
  assert.match(check({ ...org, email: 'nobody' }).errors[0], /must be an address/);
  // name fields do not matter in name-only mode
  assert.deepEqual(check({ ...base, country: 'USA' }).errors, []);

  // setup: nothing may outlive the new CA
  const short = check({ ...base, ca_days: 365, cert_days: 400 }, { ca: { days: 365 }, serverDays: 500 });
  assert.equal(short.errors.length, 2);
  // existing CA: certificates are cut at its end, which is a warning
  const now = new Date('2026-01-01T00:00:00Z');
  const w = check(base, { ca: { end: new Date('2026-06-01T00:00:00Z') }, now });
  assert.deepEqual(w.errors, []);
  assert.match(w.warnings[0], /end with the CA/);
});

test('body and summary', () => {
  assert.deepEqual(body({ ...base, cert_days: '400', dn: 'org', country: 'de', org: ' Example GmbH ' }), {
    ca_days: 3650, cert_days: 400, crl_days: 3650, dn: 'org', country: 'DE', province: '', city: '', org: 'Example GmbH', ou: '', email: '',
  });
  assert.equal(summary(base), 'certificates 825 days · CRL 3650 days · name only');
  assert.equal(summary({ ...base, dn: 'org', org: 'Example' }), 'certificates 825 days · CRL 3650 days · name and Example');
  assert.equal(summary(null), '');
});

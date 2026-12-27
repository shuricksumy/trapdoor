import { test } from 'node:test';
import assert from 'node:assert/strict';
import { asksLogin, ifaceName, linuxSteps, loginProblem, wgLinuxSteps } from './linuxSetup.js';

test('whether a template asks for a login', () => {
  assert.equal(asksLogin('client\nauth-user-pass\nauth-nocache\n'), true);
  assert.equal(asksLogin('client\n  auth-user-pass /etc/x\r\n'), true);
  assert.equal(asksLogin('client\n# auth-user-pass\nauth-user-pass-verify x\n'), false);
  assert.equal(asksLogin('<extra>\nauth-user-pass\n</extra>\nclient\n'), false);
  assert.equal(asksLogin(undefined), false);
});

test('a machine alone cannot type a code, nor go without a password', () => {
  assert.equal(loginProblem(false, { totp: true }), '');
  assert.equal(loginProblem(true, { totp: true, static_password: true }), 'code');
  assert.equal(loginProblem(true, { totp: false, static_password: false }), 'password');
  assert.equal(loginProblem(true, { totp: false, static_password: true }), '');
});

test('the commands name this client', () => {
  const s = linuxSteps('office-router', true);
  assert.match(s.install, /^sudo install -m 600 office-router\.conf \/etc\/openvpn\/client\/office-router\.conf && .*restart openvpn-client@office-router$/);
  assert.match(s.password, /umask 077; IFS= read -rsp .* printf "%s\\n%s\\n" "office-router" "\$p" > \/etc\/openvpn\/client\/office-router\.pass/);
  assert.match(s.unstick, /kill -s KILL openvpn-client@office-router;/);
  const plain = linuxSteps('nas', false);
  assert.equal(plain.password + plain.unstick, '');
  assert.ok(!plain.remove.includes('.pass'));
});

test('an interface name wg-quick takes', () => {
  assert.equal(ifaceName('office-router'), 'office-router');
  assert.equal(ifaceName('anna@example.com-laptop'), 'anna-example.co');
  for (const n of ['a', 'anna@example.com', 'x'.repeat(64)]) assert.match(ifaceName(n), /^[a-zA-Z0-9_=+.-]{1,15}$/);
});

test('WireGuard and AmneziaWG commands', () => {
  const s = wgLinuxSteps('warehouse-router-2', { dns: true });
  assert.equal(s.install, 'sudo install -D -m 600 warehouse-router-2.conf /etc/wireguard/warehouse-route.conf && sudo systemctl enable wg-quick@warehouse-route && sudo systemctl restart wg-quick@warehouse-route');
  assert.match(s.dns, /command -v resolvconf \|\| apt install openresolv/);
  assert.equal(wgLinuxSteps('nas').dns, '');
  const a = wgLinuxSteps('nas', { awg: true });
  assert.match(a.install, /\/etc\/amnezia\/amneziawg\/nas\.conf .*restart awg-quick@nas$/);
  assert.equal(a.status, 'sudo awg show nas');
});

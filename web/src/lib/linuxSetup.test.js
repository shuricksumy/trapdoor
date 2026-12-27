import { test } from 'node:test';
import assert from 'node:assert/strict';
import { asksLogin, linuxSteps, loginProblem } from './linuxSetup.js';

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

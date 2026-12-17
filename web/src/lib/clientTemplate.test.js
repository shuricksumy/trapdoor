import { test } from 'node:test';
import assert from 'node:assert/strict';
import { templateRemotes } from './clientTemplate.js';

test('templateRemotes', () => {
  assert.deepEqual(templateRemotes(''), []);
  assert.deepEqual(templateRemotes(undefined), []);
  assert.deepEqual(templateRemotes('client\nremote vpn.example.com 1194\nproto udp\n'), ['vpn.example.com 1194']);
  assert.deepEqual(templateRemotes('# remote old.example.com 1\n;remote x 2\nremote 203.0.113.10\n'), ['203.0.113.10']);
  assert.deepEqual(
    templateRemotes('remote a.example.com 1194 udp\nremote a.example.com 1194 tcp-client\nremote b.example.com 443\n'),
    ['a.example.com 1194', 'b.example.com 443'],
  );
  assert.deepEqual(templateRemotes('<connection>\nremote c.example.com 443 tcp-client\n</connection>\n'), ['c.example.com 443']);
  assert.deepEqual(templateRemotes('<ca>\nremote not-a-line 1\n</ca>\nremote real.example.com 1194\n'), ['real.example.com 1194']);
});

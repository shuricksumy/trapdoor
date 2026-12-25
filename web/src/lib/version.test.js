import { test } from 'node:test';
import assert from 'node:assert/strict';

import { shortVersion, versionURL, updateText, showUpdate, repoURL } from './version.js';

test('versions link to their release notes', () => {
  assert.equal(versionURL('0.17.1'), repoURL + '/releases/tag/v0.17.1');
  assert.equal(versionURL('v0.17.1'), repoURL + '/releases/tag/v0.17.1');
  assert.equal(versionURL('latest'), repoURL);
  assert.equal(versionURL('v0.17.1-3-gabc1234'), repoURL);
  assert.equal(shortVersion('v0.17.1-3-gabc1234'), 'v0.17.1+');
  assert.equal(shortVersion('0.17.1'), '0.17.1');
});

test('the notice about a newer release', () => {
  const u = { version: '0.18.0' };
  assert.equal(updateText(u, '0.17.1'), 'Trapdoor 0.18.0 is out; this is 0.17.1.');
  assert.equal(updateText(u, 'v0.17.1-3-gabc1234'), 'Trapdoor 0.18.0 is out; this is 0.17.1+.');
  assert.equal(updateText(u, 'latest'), 'Trapdoor 0.18.0 is out; this build is older.');
  assert.equal(showUpdate(u, '', true), true);
  assert.equal(showUpdate(u, '0.18.0', true), false); // hidden until the next one
  assert.equal(showUpdate(u, '0.17.2', true), true);
  assert.equal(showUpdate(u, '', false), false); // a read-only account cannot update it
  assert.equal(showUpdate(undefined, '', true), false);
});

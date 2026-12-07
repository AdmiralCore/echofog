import { test } from 'node:test';
import assert from 'node:assert/strict';
import files from '../src/lib/i18n/ns/files.js';
import { failKey, stallKey } from '../src/lib/filefail.js';

// The reasons the core names (internal/v2/app, FileErr*). Anything else it says is English meant for a log.
const KNOWN = [
  [{ dir: 'out', error: 'interrupted by a restart' }, 'files.fail.restart'],
  [{ dir: 'in', error: 'interrupted by a restart' }, 'files.fail.restartIn'],
  [{ dir: 'out', error: 'source-missing' }, 'files.fail.sourceMissing'],
  [{ dir: 'out', error: 'source-changed' }, 'files.fail.sourceChanged'],
  [{ dir: 'out', error: 'share-failed' }, 'files.fail.share'],
  [{ dir: 'out', error: 'expired: nobody took the file' }, 'files.fail.expired'],
  [{ dir: 'in', error: 'files: unavailable: stream reset' }, 'files.fail.other'],
  [{ dir: 'in', error: 'constructor' }, 'files.fail.other'],
];

test('a failed transfer says why in the words of the window, never in those of the core', () => {
  for (const [xfer, key] of KNOWN) {
    assert.equal(failKey(xfer), key, xfer.error);
    assert.ok(files.en[key], `en ${key}`);
    assert.ok(files.ru[key], `ru ${key}`);
    assert.match(files.ru[key], /[а-яё]/i, key);
  }
});

test('a download that waits for room says so, not that the contact is away', () => {
  assert.equal(stallKey({ error: 'disk-full' }), 'files.stalledDisk');
  assert.equal(stallKey({ error: '' }), 'files.stalled');
});

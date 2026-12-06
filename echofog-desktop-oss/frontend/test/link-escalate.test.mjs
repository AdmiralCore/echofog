import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createLinkKeeper } from '../src/lib/medialink.js';

// FREEZE-1b F2: an answered restart is not a repaired link. Only the link coming up (up()) clears the failures;
// three restarts in a row that answer but bring no link up escalate to the person, once.
// waits for what the test expects to happen, by the turns of the loop and not by milliseconds: a slow machine only takes
// more turns (the cap keeps a test that never gets there from hanging)
const until = async (done) => {
  for (let i = 0; i < 1e6 && !done(); i++) await new Promise((r) => setImmediate(r));
};

test('restarts that answer but bring no link up escalate after maxAuto, not forever', async () => {
  let restarts = 0;
  let failed = 0;
  const k = createLinkKeeper({
    restart: async () => { restarts++; },
    alive: () => true,
    wait: () => new Promise((r) => setImmediate(r)),
    timeout: () => new Promise(() => {}),
    maxAuto: 3,
    onFailed: () => failed++,
  });
  k.lost();
  await until(() => failed > 0);
  assert.equal(failed, 1, 'escalated once');
  assert.equal(k.failed, true);
  assert.equal(restarts, 3, 'three answered restarts, then the person decides');
});

// FREEZE-1b F3: the person's retry always starts the tries, and says whether it did (no endless spinner).
test('retry() says whether it started tries; it starts nothing when the link did not fail', async () => {
  const k = createLinkKeeper({
    restart: async () => {},
    alive: () => true,
    wait: () => new Promise((r) => setImmediate(r)),
    timeout: () => new Promise(() => {}),
    maxAuto: 1,
    onFailed: () => {},
  });
  assert.equal(k.retry(), false, 'not failed: nothing to retry');
  k.lost();
  await until(() => k.failed);
  assert.equal(k.failed, true);
  assert.equal(k.retry(), true, 'after a failure the retry starts the tries');
  assert.equal(k.running, true);
});

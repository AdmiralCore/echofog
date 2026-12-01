import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { judgeBridge, createShowWatch, createRebuildGate, createDeferredRetry } from '../src/lib/bridgewatch.js';

// FREEZE-1f item 1: the bytes come, the frames do not decode (the decoder is stuck). That is a freeze: first a
// keyframe request, then, if it still does not decode, a restart. Nothing is left to the picture's own look.
function clock() {
  let t = 0;
  return { now: () => t, add: (ms) => { t += ms; } };
}

test('judge: bytes keep coming, frames do not decode, on a connection that is up: stuck', () => {
  const prev = { shown: 5, decoded: 10, bytes: 100, vbytes: 50, connected: true };
  assert.equal(judgeBridge(prev, { shown: 5, decoded: 10, bytes: 300, vbytes: 300, connected: true }), 'stuck');
});

test('watch: stuck for one window asks for a keyframe once; stuck for two windows restarts once', async () => {
  const c = clock();
  let keyframes = 0;
  let stalls = 0;
  let bytes = 100;
  const w = createShowWatch({
    readShown: async () => 5,
    readStats: async () => { bytes += 100; return { decoded: 10, bytes, vbytes: bytes }; },
    readState: () => 'connected',
    onStuck: () => keyframes++,
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 2; i++) { c.add(1000); await w.tick(); }
  assert.equal(keyframes, 0, 'inside the first window');
  for (let i = 0; i < 2; i++) { c.add(1000); await w.tick(); }
  assert.equal(keyframes, 1, 'after one window: the keyframe request');
  assert.equal(stalls, 0, 'and no restart yet');
  for (let i = 0; i < 3; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 1, 'after the second window: the restart, once');
  assert.equal(keyframes, 1, 'the keyframe request is not repeated');
});

test('a stuck decoder that starts to decode again is no stall', async () => {
  const c = clock();
  let stalls = 0;
  // stuck from 3 s to 6 s (bytes come, no decode); then the decoder runs again and the pictures are shown (shown
  // moves with the decode: a decode that shows nothing is a freeze, not a recovery)
  let decoded = 10;
  let bytes = 100;
  let shown = 5;
  const w = createShowWatch({
    // the shown count and the decode count are sampled in the same look (the look's time decides both)
    readShown: async () => {
      if (c.now() < 3000 || c.now() >= 6000) shown += 5;
      return shown;
    },
    readStats: async () => {
      bytes += 100;
      if (c.now() < 3000 || c.now() >= 6000) decoded += 5;
      return { decoded, bytes };
    },
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 10; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 0, 'frames decode again: nothing to restart');
});

// FREEZE-1f item 2: a rebuild waiting for its pause is cancelled when a shown frame arrives (the picture is alive)
test('a shown frame cancels the rebuild that waits for its pause (wiring in the call service)', () => {
  const service = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
  const onProgress = [...service.matchAll(/onProgress: \(\) => \{([^}]*)\}/g)].map((m) => m[1]);
  assert.ok(onProgress.length >= 2, 'both watches reset the escalation on progress');
  for (const body of onProgress) assert.match(body, /this\.rebuild\?\.cancel\(\)/);
});

test('cancel on a shown frame: the waiting rebuild does not run after the picture is back', async () => {
  let t = 0;
  let timers = 0;
  let runs = 0;
  const gate = createRebuildGate({ minGapMs: 10000, now: () => t });
  const d = createDeferredRetry({
    gate,
    run: async () => { runs++; },
    setTimer: () => { timers++; return 1; },
    clearTimer: () => { timers--; },
  });
  d.request('pc');
  await new Promise((r) => setImmediate(r));
  t = 3000;
  assert.equal(d.request('pc'), 'deferred');
  assert.equal(timers, 1);
  d.cancel();
  assert.equal(timers, 0, 'the timer is taken away');
});

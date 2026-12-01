import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createOverlayGuard } from '../src/lib/overlay.js';

// STREAM-FX-1 contract: a handler on the call bus that throws switches the overlay layer off until the call ends;
// it is not retried, the layer is cleared, one line goes to the log. The video is not touched (no code here).
test('a handler that throws switches the layer off: no retry, one log line, cleared once', () => {
  const logs = [];
  let cleared = 0;
  let calls = 0;
  const g = createOverlayGuard({ log: (m) => logs.push(m), clear: () => cleared++ });
  const boom = g.wrap('danmaku', () => { calls++; throw new Error('bad'); });
  boom(); boom(); boom();
  assert.equal(calls, 1, 'the handler ran once, not again');
  assert.equal(g.enabled(), false, 'layer off');
  assert.equal(cleared, 1, 'cleared once');
  assert.equal(logs.length, 1, 'one line in the log');
  assert.match(logs[0], /danmaku/);
});

test('a handler that works keeps the layer on and is called each time', () => {
  let calls = 0;
  const g = createOverlayGuard({ log: () => {}, clear: () => {} });
  const ok = g.wrap('scrawl', () => { calls++; });
  ok(); ok();
  assert.equal(calls, 2);
  assert.equal(g.enabled(), true);
});

test('after the layer is off, the other handlers do not run either', () => {
  let other = 0;
  const g = createOverlayGuard({ log: () => {}, clear: () => {} });
  g.wrap('danmaku', () => { throw new Error('x'); })();
  g.wrap('paint', () => { other++; })();
  assert.equal(other, 0);
});

// 1b: the tile makes the overlay anew on every focus; what a throw switched off stays off until the call ends
test('a new overlay of the same call stays off; another call starts on', () => {
  let call = 'call-A-1b';
  const make = (hits) => {
    const g = createOverlayGuard({ callKey: () => call });
    return { g, run: g.wrap('danmaku', (bad) => { hits.push(call); if (bad) throw new Error('x'); }) };
  };
  const hits = [];
  make(hits).run(true);
  const again = make(hits);
  again.run(false);
  assert.equal(again.g.enabled(), false, 'the new instance is off');
  assert.deepEqual(hits, ['call-A-1b'], 'its handler did not run');
  call = 'call-B-1b';
  assert.equal(again.g.enabled(), true, 'the next call is not affected');
  again.run(false);
  assert.deepEqual(hits, ['call-A-1b', 'call-B-1b']);
});

test('the overlay gives its guard the ID of the call', () => {
  const src = readFileSync(new URL('../src/lib/components/call/StageOverlay.svelte', import.meta.url), 'utf8');
  assert.match(src, /createOverlayGuard\(\{\s*callKey: \(\) => get\(callState\)\.callId/);
});

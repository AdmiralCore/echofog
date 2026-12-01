import { test } from 'node:test';
import assert from 'node:assert/strict';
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

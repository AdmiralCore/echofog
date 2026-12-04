import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createCatchUp, CATCHUP_AFTER_MS, CATCHUP_GAP_MS, CATCHUP_REARM_MS } from '../src/lib/catchup.js';

// Readings as taken every 2 s: jbMs — what a frame spent in the buffer, refMs — the delay asked for (by the page, or
// by the browser itself when it asks for more). Figures from Edge 158 with a target of 100 ms: healthy 94..98 ms,
// after a spell of 80 ms jitter 110..118 ms for the rest of a minute.
function viewer() {
  const c = createCatchUp();
  let now = 0;
  const fired = [];
  const feed = (jbMs, times = 1, { refMs = 100, setMs = 100, jitterMs = 1 } = {}) => {
    for (let i = 0; i < times; i++) {
      now += 2000;
      if (c.check({ jbMs, refMs, setMs, jitterMs, now })) fired.push(now);
    }
    return now;
  };
  return { feed, fired };
}

test('a picture that holds its target is left alone', () => {
  const v = viewer();
  for (const jb of [96, 97.4, 94.6, 96.5, 95.1, 97, 96]) v.feed(jb, 5);
  assert.deepEqual(v.fired, []);
});

test('a buffer that stays above its target is asked down, only after it stayed there', () => {
  const v = viewer();
  const healthy = v.feed(96, 10);
  v.feed(115, Math.floor(CATCHUP_AFTER_MS / 2000));
  assert.deepEqual(v.fired, [], 'not before it stayed there');
  v.feed(115);
  assert.deepEqual(v.fired, [healthy + 2000 + CATCHUP_AFTER_MS]);
});

test('one ask for one spell: the browser statistic stays high after the delay is gone', () => {
  const v = viewer();
  v.feed(96, 10);
  v.feed(115, 25);
  assert.equal(v.fired.length, 1, 'not every ten seconds while the same reading goes on');
  v.feed(115, Math.ceil(CATCHUP_REARM_MS / 2000));
  assert.equal(v.fired.length, 2, 'but not never: after a long while it is tried again');
});

test('a picture that came back and fell behind again is asked down again, never sooner than the gap', () => {
  const v = viewer();
  v.feed(96, 10);
  v.feed(115, 4);
  assert.equal(v.fired.length, 1);
  v.feed(96, 1);
  v.feed(115, 8);
  assert.equal(v.fired.length, 2);
  assert.ok(v.fired[1] - v.fired[0] >= CATCHUP_GAP_MS);
});

test('nothing is asked while the network is still shaking: showing at once would break the pace', () => {
  const v = viewer();
  v.feed(96, 10);
  v.feed(130, 20, { jitterMs: 25 });
  assert.deepEqual(v.fired, []);
});

test('one low reading of a frozen second does not become what the picture is measured against', () => {
  const v = viewer();
  v.feed(96, 10);
  v.feed(34, 1);
  v.feed(96, 20);
  assert.deepEqual(v.fired, []);
});

test('a target just changed: the buffer is given the time to follow it', () => {
  const v = viewer();
  v.feed(96, 10);
  v.feed(96, 3, { refMs: 40, setMs: 40 });
  assert.deepEqual(v.fired, []);
});

test('with no target of the page the buffer is measured against the one of the browser', () => {
  const v = viewer();
  v.feed(23.2, 10, { refMs: 12.5, setMs: 0 });
  v.feed(35.4, 8, { refMs: 13.2, setMs: 0 });
  assert.equal(v.fired.length, 1);
});

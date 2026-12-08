import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createPace, paceKind } from '../src/lib/pace-loop.js';
import { syncTarget, jitterTarget } from '../src/lib/pace.js';

const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

// A receiver as the browser gives it: getStats() resolves to a report with forEach, jitterBufferTarget is a property.
function video(jitterSec, state = 'live') {
  return { kind: 'video', track: { readyState: state }, jitterBufferTarget: null, getStats: async () => new Map([['x', { type: 'inbound-rtp', kind: 'video', jitter: jitterSec }]]) };
}
function audio(delaySec, emitted, state = 'live') {
  return { kind: 'audio', track: { readyState: state }, jitterBufferTarget: null, getStats: async () => new Map([['x', { type: 'inbound-rtp', kind: 'audio', jitterBufferDelay: delaySec, jitterBufferEmittedCount: emitted }]]) };
}
// Map.forEach passes (value, key): the service uses report.forEach((r) => ...), as the browser's report does.
const mk = (extra = {}) => {
  const timers = [];
  const p = createPace({
    ctx: () => ({ outputLatency: 0.04, baseLatency: 0.002 }),
    setTimer: (fn, ms) => { timers.push({ fn, ms, cleared: false }); return timers.length - 1; },
    clearTimer: (id) => { if (timers[id]) timers[id].cleared = true; },
    log: { warn() {} },
    ...extra,
  });
  return { p, timers };
};

test('only watched pictures and the sound of a stream are tracked; our own preview and voices are not', () => {
  assert.equal(paceKind('v0', 'video'), 'video');
  assert.equal(paceKind('s2', 'audio'), 'audio');
  assert.equal(paceKind('p0', 'video'), null, 'our own preview goes at once');
  assert.equal(paceKind('a1', 'audio'), null, 'a voice of the room is not the sound of a stream');
  assert.equal(paceKind('w0', 'audio'), null);
  assert.equal(paceKind('', 'video'), null);
});

test('a picture with no sound is delayed by the network jitter only; the jitter is read in seconds and used in ms', async () => {
  const { p } = mk();
  const v = video(0.02); // 20 ms
  p.add(v, 'video');
  await p.tick();
  assert.equal(v.jitterBufferTarget, jitterTarget(20));
  assert.equal(v.jitterBufferTarget, 50);
});

test('with the sound of a stream the picture waits for it: audio buffer in ms, output latency of the audio context added', async () => {
  const { p } = mk();
  const v = video(0.003), a = audio(3, 100); // 3 s over 100 samples = 30 ms
  p.add(v, 'video'); p.add(a, 'audio');
  await p.tick();
  assert.equal(v.jitterBufferTarget, syncTarget({ audioJbMs: 30, outLatMs: 42 }));
  assert.equal(a.jitterBufferTarget, null, 'the sound itself is not delayed');
});

test('every watched picture gets the target, the sound receivers never do', async () => {
  const { p } = mk();
  const v1 = video(0.001), v2 = video(0.001), a = audio(3, 100);
  [v1, v2].forEach((v) => p.add(v, 'video')); p.add(a, 'audio');
  await p.tick();
  assert.equal(v1.jitterBufferTarget, v2.jitterBufferTarget);
  assert.ok(v1.jitterBufferTarget > 100);
});

test('an ended track stops counting: the picture returns to the network-only target', async () => {
  const { p } = mk();
  const v = video(0.001), a = audio(3, 100);
  p.add(v, 'video'); p.add(a, 'audio');
  await p.tick();
  assert.ok(v.jitterBufferTarget > 100);
  a.track.readyState = 'ended';
  await p.tick();
  assert.ok(v.jitterBufferTarget < 20, `target ${v.jitterBufferTarget}`);
});

test('the check runs every 2 seconds, once, and stop clears the timer and forgets the receivers', async () => {
  const { p, timers } = mk();
  p.add(video(0.001), 'video');
  p.start(); p.start();
  assert.equal(timers.length, 1, 'a second start does not add a second timer');
  assert.equal(timers[0].ms, 2000);
  const v = video(0.05);
  p.add(v, 'video');
  p.stop();
  assert.equal(timers[0].cleared, true);
  await p.tick();
  assert.equal(v.jitterBufferTarget, null, 'nothing is set after stop');
  p.start();
  assert.equal(timers.length, 2, 'it can start again');
});

test('a stats failure is logged and does not stop the loop', async () => {
  const warns = [];
  const { p, timers } = mk({ log: { warn: (...a) => warns.push(a) } });
  const bad = { kind: 'video', track: { readyState: 'live' }, getStats: async () => { throw new Error('gone'); } };
  p.add(bad, 'video');
  p.start();
  await timers[0].fn();
  assert.equal(warns.length, 1);
  assert.equal(timers[0].cleared, false);
});

test('the older browsers\' playoutDelayHint is used in seconds when jitterBufferTarget does not exist', async () => {
  const { p } = mk();
  const v = { track: { readyState: 'live' }, playoutDelayHint: null, getStats: async () => new Map([['x', { type: 'inbound-rtp', kind: 'video', jitter: 0.02 }]]) };
  p.add(v, 'video');
  await p.tick();
  assert.equal(v.playoutDelayHint, 0.05);
});

test('the call service routes its tracks through the loop and stops it with the connection', () => {
  const src = callSource();
  assert.match(src, /from '\.\.\/pace-loop\.js'/);
  assert.match(src, /paceKind\(slot, ev\.track\.kind\)/);
  assert.match(src, /this\.pace\.add\(ev\.receiver, kind, slot\)/);
  assert.match(src, /this\.pace\.stop\(\);\s*\n\s*try \{ this\.pc\.close\(\); \}/, 'stopped before the connection closes');
  assert.doesNotMatch(src, /paceTick|paceRx|setPlayout/, 'no second copy of the loop is left in the service');
});

// a watched picture whose buffer is read as the browser counts it: running sums over the frames shown
function buffered() {
  const sum = { jitterBufferDelay: 0, jitterBufferEmittedCount: 0, jitterBufferTargetDelay: 0 };
  const v = {
    kind: 'video', track: { readyState: 'live' }, jitterBufferTarget: null,
    jbMs: 12,
    getStats: async () => {
      sum.jitterBufferEmittedCount += 120;
      sum.jitterBufferDelay += (120 * v.jbMs) / 1000;
      sum.jitterBufferTargetDelay += (120 * 12) / 1000;
      return new Map([['x', { type: 'inbound-rtp', kind: 'video', jitter: 0.001, ...sum }]]);
    },
  };
  return v;
}

test('a watched picture that stays behind its target is reported by its slot, a healthy one is not', async () => {
  const asked = [];
  let now = 0;
  const { p } = mk({ now: () => now, catchUp: (slot) => asked.push(slot) });
  const behind = buffered(), fine = buffered();
  p.add(behind, 'video', 'v1');
  p.add(fine, 'video', 'v0');
  const run = async (n) => { for (let i = 0; i < n; i++) { now += 2000; await p.tick(); } };
  await run(8);
  assert.deepEqual(asked, []);
  behind.jbMs = 40;
  await run(8);
  assert.deepEqual(asked, ['v1']);
});

test('the call service asks the app to catch up, by the slot of the track', () => {
  const s = callSource();
  assert.match(s, /catchUp: \(slot\) => app\(\)\.CallCatchUpView\?\.\(slot\)/);
  assert.match(s, /this\.pace\.add\(ev\.receiver, kind, slot\)/);
});

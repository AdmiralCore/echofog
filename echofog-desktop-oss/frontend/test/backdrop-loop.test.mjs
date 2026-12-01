import { test } from 'node:test';
import assert from 'node:assert/strict';

// STREAM-FREEZE-2: the shared frame loop of the tile backdrops. A backdrop that throws or keeps taking
// its budget is switched off by itself; the others draw every frame and nothing escapes the loop.

let clock = 0;
let pending = null;
Object.defineProperty(globalThis, 'performance', { value: { now: () => clock }, configurable: true, writable: true });
globalThis.requestAnimationFrame = (cb) => { pending = cb; return 1; };
const { animate, faults } = await import('../src/lib/components/call/backdrops/loop.js');

// advance the clock by ms and run the frame the loop asked for
function tick(ms = 100) {
  clock += ms;
  const cb = pending;
  pending = null;
  if (cb) cb(clock);
}

test('a backdrop that throws does not stop the others in the same frame', () => {
  const healthy = [];
  const stopBad = animate(function brokenOne() { throw new Error('boom'); });
  const stopOk = animate(function steadyOne() { healthy.push(clock); });
  for (let i = 0; i < 5; i++) tick();
  assert.equal(healthy.length, 5, 'the steady backdrop drew every frame');
  stopBad();
  stopOk();
});

test('a broken backdrop is switched off after its first exception, and that is recorded', () => {
  let calls = 0;
  const stop = animate(function flaky() { calls++; throw new Error('x'); });
  for (let i = 0; i < 4; i++) tick();
  assert.equal(calls, 1, 'not called again once off');
  assert.ok(faults.some((f) => f.name === 'flaky' && f.why === 'error'));
  stop();
});

test('a backdrop that keeps taking more than its budget is slowed, then switched off', () => {
  let calls = 0;
  const stop = animate(function heavy() { calls++; clock += 80; });
  let steady = 0;
  const stopOk = animate(function neighbour() { steady++; });
  for (let i = 0; i < 40; i++) tick();
  assert.ok(faults.some((f) => f.name === 'heavy' && f.why === 'budget'), 'switched off for the budget');
  assert.ok(calls <= 4, 'it stopped drawing: only the frames before the switch');
  assert.ok(steady >= 39, 'the neighbour drew on every frame');
  stop();
  stopOk();
});

test('stopping a backdrop takes it out of the loop', () => {
  let calls = 0;
  const stop = animate(function leaving() { calls++; });
  tick();
  stop();
  const before = calls;
  tick();
  assert.equal(calls, before);
});

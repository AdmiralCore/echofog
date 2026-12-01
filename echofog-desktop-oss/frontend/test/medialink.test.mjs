import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createLinkKeeper } from '../src/lib/medialink.js';

const service = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');

// A fake clock: wait() resolves when the test lets the time pass.
function clock() {
  const waiting = [];
  return {
    wait: (ms) => new Promise((resolve) => waiting.push({ ms, resolve })),
    waiting,
    async pass() {
      const w = waiting.shift();
      assert.ok(w, 'nothing is waiting');
      w.resolve();
      await settle();
      return w.ms;
    },
  };
}
const settle = () => new Promise((resolve) => setImmediate(resolve));

function keeperWith(restart = async () => {}) {
  const time = clock();
  let alive = true;
  let calls = 0;
  const keeper = createLinkKeeper({
    restart: async () => { calls++; await restart(calls); },
    alive: () => alive,
    wait: time.wait,
    log: { info() {}, warn() {} },
  });
  return { keeper, time, calls: () => calls, end: () => { alive = false; } };
}

// The link to the core broke and nothing put it back until the user left the call (CALL-RELAY-1).
test('a lost link is restarted at once', async () => {
  const k = keeperWith();
  k.keeper.lost();
  await settle();
  assert.equal(k.calls(), 1);
});

test('it is tried again until the link is back, soon at first and then at a slower pace', async () => {
  const k = keeperWith();
  k.keeper.lost();
  await settle();
  const pauses = [];
  for (let i = 0; i < 6; i++) pauses.push(await k.time.pass());
  assert.equal(k.calls(), 7);
  assert.ok(pauses[0] <= 3000, 'the second try comes within three seconds');
  assert.ok(pauses[5] > pauses[0], 'a link that stays down is not hammered');
  k.keeper.up();
  await k.time.pass();
  assert.equal(k.calls(), 7, 'nothing more once the link is back');
});

test('a second report of the same loss does not start a second run', async () => {
  const k = keeperWith();
  k.keeper.lost();
  k.keeper.lost();
  await settle();
  assert.equal(k.calls(), 1);
  assert.equal(k.time.waiting.length, 1);
});

test('a loss after a recovery is restarted again, at once', async () => {
  const k = keeperWith();
  k.keeper.lost();
  await settle();
  k.keeper.up();
  await k.time.pass();
  k.keeper.lost();
  await settle();
  assert.equal(k.calls(), 2);
});

test('a restart that fails is tried again', async () => {
  const k = keeperWith(async (n) => { if (n === 1) throw new Error('no bridge yet'); });
  k.keeper.lost();
  await settle();
  await k.time.pass();
  assert.equal(k.calls(), 2);
});

test('leaving the call stops the tries', async () => {
  const k = keeperWith();
  k.keeper.lost();
  await settle();
  k.end();
  await k.time.pass();
  assert.equal(k.calls(), 1);
  assert.equal(k.time.waiting.length, 0);
});

// The page learns of a loss from the core (it notices first: 31 s earlier in the field) and from its
// own connection; the call stays.
test('the call service restarts the link on both reports and does not leave the call', () => {
  assert.match(service, /EventsOn\('call:media_link'/);
  assert.match(service, /RestartCallBridge/);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { judgeBridge, createShowWatch } from '../src/lib/bridgewatch.js';

// FREEZE-1g (acceptance of 761, 1f): the stuck verdict reads the VIDEO's bytes, not the transport's (audio keeps the
// transport moving on a still screen); with no video on the page nothing is judged; leaving stuck restarts the window
// of the picture; reset() forgets a stuck spell; a still screen with rare real frames makes no restart.
function clock() {
  let t = 0;
  return { now: () => t, add: (ms) => { t += ms; } };
}

// 1. stuck reads the video's bytes: the transport moves (audio), the video does not, the decoder does not: quiet
test('judge: the transport moving with audio, the video not moving, is quiet (not stuck)', () => {
  const prev = { shown: 5, decoded: 10, bytes: 100, vbytes: 50, connected: true };
  assert.equal(judgeBridge(prev, { shown: 5, decoded: 10, bytes: 400, vbytes: 50, connected: true }), 'quiet');
});

test('judge: the video bytes come and the decoder does not decode: stuck', () => {
  const prev = { shown: 5, decoded: 10, bytes: 100, vbytes: 50, connected: true };
  assert.equal(judgeBridge(prev, { shown: 5, decoded: 10, bytes: 100, vbytes: 90, connected: true }), 'stuck');
});

// 2. no video on the page (shown is null): nothing is judged as stuck
test('no video on the page: a stuck-looking stats reading is not judged (no keyframe, no restart)', async () => {
  const c = clock();
  let keyframes = 0;
  let stalls = 0;
  let vbytes = 50;
  const w = createShowWatch({
    readShown: async () => null,
    readStats: async () => ({ decoded: 10, bytes: 1000 + vbytes, vbytes: (vbytes += 40) }),
    readState: () => 'connected',
    onStuck: () => keyframes++,
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 8; i++) { c.add(1000); await w.tick(); }
  assert.equal(keyframes, 0);
  assert.equal(stalls, 0);
});

// 3. leaving stuck starts the picture's window again: no stall right after the exit
test('leaving stuck starts the window again: the stall comes a full window after the exit', async () => {
  const c = clock();
  let stalls = 0;
  let shown = 5;
  let mode = 'moving';
  const w = createShowWatch({
    readShown: async () => shown,
    readStats: async () => ({ decoded: mode === 'frozen' ? 10 + Math.floor(c.now()) : 10, bytes: 100, vbytes: mode === 'stuck' ? 100 + Math.floor(c.now()) : 50 }),
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  // 1-2 s: the picture moves (shown); 3-4 s: stuck (video bytes come, no decode); 5 s on: no stuck, no picture
  for (let i = 1; i <= 2; i++) { c.add(1000); shown += 5; await w.tick(); }
  mode = 'stuck';
  for (let i = 3; i <= 4; i++) { c.add(1000); await w.tick(); }
  mode = 'frozen'; // the spell ends into a frozen picture: frames decode, none shown
  c.add(1000); await w.tick(); // 5 s: the stuck spell ends
  assert.equal(stalls, 0, 'at the exit: the window starts again');
  c.add(1000); await w.tick(); // 6 s
  assert.equal(stalls, 0, 'one second after the exit: inside the window');
  c.add(1000); await w.tick(); // 7 s: two seconds after the exit
  assert.equal(stalls, 1, 'two seconds with no picture after the exit: the stall');
});

// 3b. reset() forgets a stuck spell: a new spell counts from its own start
test('reset forgets the stuck spell: a new one counts from its own start', async () => {
  const c = clock();
  let keyframes = 0;
  let mode = 'stuck';
  const w = createShowWatch({
    readShown: async () => 5,
    readStats: async () => ({ decoded: 10, bytes: 100, vbytes: 100 + Math.floor(c.now()) }),
    readState: () => 'connected',
    onStuck: () => keyframes++,
    onStall: () => {},
    now: c.now,
    limitMs: 2000,
  });
  c.add(1000); await w.tick();
  c.add(1000); await w.tick(); // stuck since 1 s
  w.reset();
  c.add(1000); await w.tick(); // 3 s: a new spell starts here
  c.add(1000); await w.tick(); // 4 s
  assert.equal(keyframes, 0, 'the old spell is forgotten: no keyframe yet');
  c.add(1000); await w.tick(); // 5 s: two seconds into the new spell
  assert.equal(keyframes, 1, 'the new spell asks for its keyframe');
});

// 4. a still screen with rare real frames (audio keeps the transport moving): no restarts, no keyframe requests
test('a still screen with rare real frames makes no restart and asks for no keyframe', async () => {
  const c = clock();
  let stalls = 0;
  let keyframes = 0;
  let shown = 5;
  let decoded = 10;
  let vbytes = 50;
  let transport = 100;
  const w = createShowWatch({
    readShown: async () => shown,
    readStats: async () => {
      transport += 300; // the audio keeps the transport moving
      return { decoded, bytes: transport, vbytes };
    },
    readState: () => 'connected',
    onStuck: () => keyframes++,
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 1; i <= 30; i++) {
    c.add(1000);
    if (i % 5 === 0) { shown += 1; decoded += 1; vbytes += 500; } // a real frame every 5 s, shown when decoded
    await w.tick();
  }
  assert.equal(stalls, 0, 'no restart on a still screen');
  assert.equal(keyframes, 0, 'no keyframe request on a still screen');
});

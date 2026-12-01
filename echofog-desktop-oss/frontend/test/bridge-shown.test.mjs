import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createShowWatch, shownFrames, createNoFrameEscalation, createRebuildGate, createDeferredRetry, judgeBridge } from '../src/lib/bridgewatch.js';

// FREEZE-1b F1: the watch counts what the window SHOWS (frames of the videos, their playing time) and the
// bridge's state, not the transport's bytes: a frozen picture over a moving transport is a dead bridge.
function clock() {
  let t = 0;
  return { now: () => t, add: (ms) => { t += ms; } };
}

test('a frozen picture is a stall, even while the transport keeps receiving bytes', async () => {
  const c = clock();
  let stalls = 0;
  let shown = 5;
  const w = createShowWatch({
    readShown: async () => shown,
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 4; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 1, 'stalled once after 2 s without a new frame');
});

test('frames that move are no stall', async () => {
  const c = clock();
  let stalls = 0;
  let shown = 0;
  const w = createShowWatch({
    readShown: async () => ++shown,
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 6; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 0);
});

test('a bridge that is failed or disconnected is a stall at once, and only once', async () => {
  const c = clock();
  let stalls = 0;
  let state = 'failed';
  const w = createShowWatch({
    readShown: async () => 1,
    readState: () => state,
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  await w.tick();
  await w.tick();
  assert.equal(stalls, 1);
  state = 'disconnected';
  c.add(100);
  await w.tick();
  assert.equal(stalls, 1, 'still the one stall until the frames move');
});

test('a connected bridge with frames that do not move after its restart is stalled again', async () => {
  const c = clock();
  let stalls = 0;
  let state = 'failed';
  const w = createShowWatch({
    readShown: async () => 7,
    readState: () => state,
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  await w.tick();
  state = 'connected';
  c.add(100);
  await w.tick();
  assert.equal(stalls, 1, 'connected again, but no frame has moved: no new call yet');
  c.add(2000);
  await w.tick();
  assert.equal(stalls, 1, 'the one stall already reported stays until the frames move');
});

test('shownFrames counts presented frames (not the playing time); null with no video', () => {
  const doc = (vids) => ({ querySelectorAll: () => vids });
  assert.equal(shownFrames(doc([])), null);
  let cb = null;
  const v = { videoWidth: 640, currentTime: 1, requestVideoFrameCallback: (f) => { cb = f; }, closest: () => null };
  const d = doc([v]);
  const a = shownFrames(d);
  cb(0, {});
  assert.equal(shownFrames(d), a + 1, 'a presented frame is one more');
  v.currentTime = 99;
  assert.equal(shownFrames(d), a + 1, 'the playing time alone is no movement (FREEZE-1c item 1)');
});

// FREEZE-1b F1 (a call with no video on the page, only sound): no shown frame to judge by is not a stall
test('a page with no video is not judged by the frames: no restart for a sound-only call', async () => {
  const c = clock();
  let stalls = 0;
  const w = createShowWatch({
    readShown: async () => null,
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 6; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 0);
});

// FREEZE-3c F1 (acceptance of 792): our own camera preview is not judged. Its moving frames must not keep a dead
// bridge alive, and a frozen remote picture is still a stall while our camera moves.
test('the own camera preview does not count: a frozen remote picture is a stall while our camera moves', async () => {
  const c = clock();
  let stalls = 0;
  let own = 0;
  const remote = { videoWidth: 640, currentTime: 1, getVideoPlaybackQuality: () => ({ totalVideoFrames: 10 }), closest: () => null };
  const camera = { videoWidth: 640, get currentTime() { return ++own; }, getVideoPlaybackQuality: () => ({ totalVideoFrames: own }), closest: () => ({}) };
  const doc = { querySelectorAll: () => [remote, camera] };
  const a = shownFrames(doc);
  own += 500;
  assert.equal(shownFrames(doc), a, 'the camera moved, the remote did not: the count is the remote one');
  const w = createShowWatch({
    readShown: async () => shownFrames(doc),
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 4; i++) { own += 50; c.add(1000); await w.tick(); }
  assert.equal(stalls, 1, 'the frozen remote picture is a stall though our camera is alive');
});

// FREEZE-1c item 1 (acceptance of 792): the playing time keeps running while the bridge is dead, so only the frames
// that the video presents count, from requestVideoFrameCallback on every bridge video.
test('a frozen picture is a stall though the playing time runs: only presented frames count', async () => {
  const c = clock();
  let stalls = 0;
  let time = 0;
  const callbacks = [];
  const video = {
    videoWidth: 640,
    get currentTime() { return time; },
    getVideoPlaybackQuality: () => ({ totalVideoFrames: 0 }),
    requestVideoFrameCallback: (cb) => { callbacks.push(cb); },
    closest: () => null,
  };
  const doc = { querySelectorAll: () => [video] };
  const w = createShowWatch({
    readShown: async () => shownFrames(doc),
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 4; i++) { time += 1; c.add(1000); await w.tick(); }
  assert.equal(stalls, 1, 'the time ran, no frame was presented: a stall');
});

test('presented frames are movement: the callback of each frame counts', async () => {
  const c = clock();
  let stalls = 0;
  const callbacks = [];
  const video = {
    videoWidth: 640,
    currentTime: 0,
    requestVideoFrameCallback: (cb) => { callbacks.push(cb); },
    closest: () => null,
  };
  const doc = { querySelectorAll: () => [video] };
  const w = createShowWatch({
    readShown: async () => shownFrames(doc),
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 4; i++) {
    for (const cb of callbacks.splice(0)) cb(0, {});
    c.add(1000);
    await w.tick();
  }
  assert.equal(stalls, 0, 'a frame is presented every second: no stall');
});

// FREEZE-1c item 2: a restart that answers and brings the link up, with no frame after it, escalates. Each stall
// with no frame since the last counts; three in a row escalate once (the bridge is rebuilt), a frame resets it.
test('restarts that come up with no frame escalate after three stalls, once; a frame resets the count', () => {
  let esc = 0;
  const e = createNoFrameEscalation({ max: 3, onEscalate: () => esc++ });
  e.stalled(); e.stalled(); e.progressed(); e.stalled(); e.stalled();
  assert.equal(esc, 0, 'a frame in between resets the count');
  e.stalled();
  assert.equal(esc, 1, 'three in a row escalate');
  e.stalled(); e.stalled(); e.stalled();
  assert.equal(esc, 2, 'and the count starts again');
});

// FREEZE-1d: a reset after a restart is not a frame: the next look with the same count is no progress
test('a reset of the watch is not progress: the count stays the same, no frame was shown', async () => {
  const c = clock();
  let progress = 0;
  const shown = 5;
  const w = createShowWatch({
    readShown: async () => shown,
    readState: () => 'connected',
    onProgress: () => progress++,
    onStall: () => {},
    now: c.now,
    limitMs: 2000,
  });
  await w.tick();
  const before = progress;
  w.reset();
  c.add(100);
  await w.tick();
  assert.equal(progress, before, 'the look after a reset counts no frame');
});

// FREEZE-1d item 1: the watch re-arms after a restart; with the link up and no frame for 10 s the chain is
// restart, restart, then one rebuild, and the rebuild gate lets only one rebuild through within the gap
test('link up and no frame for 10 s: two restarts, then exactly one rebuild', async () => {
  const c = clock();
  let restarts = 0;
  let rebuilds = 0;
  const gate = createRebuildGate({ minGapMs: 10000, now: c.now });
  const esc = createNoFrameEscalation({
    max: 3,
    onEscalate: () => { if (gate.tryStart()) { rebuilds++; gate.done(); } },
  });
  const watch = createShowWatch({
    readShown: async () => 7,
    readState: () => 'connected',
    onProgress: () => esc.progressed(),
    onStall: () => {
      if (!esc.stalled()) { restarts++; watch.reset(); } // a restart; the link comes up, the watch re-arms
    },
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 10; i++) { c.add(1000); await watch.tick(); }
  assert.equal(restarts, 2, 'two restarts first');
  assert.equal(rebuilds, 1, 'then one rebuild');
});

// FREEZE-1d: a rebuild is never two at once, and not again within the gap
test('the rebuild gate: one at a time, and a pause before the next', () => {
  let t = 0;
  const g = createRebuildGate({ minGapMs: 10000, now: () => t });
  assert.equal(g.tryStart(), true);
  assert.equal(g.tryStart(), false, 'one at a time');
  g.done();
  t = 5000;
  assert.equal(g.tryStart(), false, 'within the gap');
  t = 10000;
  assert.equal(g.tryStart(), true, 'after the gap');
});

// FREEZE-1e item 1 (case C): a rebuild refused for the pause is not lost: it runs once when the pause ends,
// one timer only; a request while one is under way is silent (busy).
function pacer(run) {
  const timers = [];
  let t = 0;
  const gate = createRebuildGate({ minGapMs: 10000, now: () => t });
  const d = createDeferredRetry({
    gate,
    run,
    setTimer: (fn, ms) => { const h = { fn, ms }; timers.push(h); return h; },
    clearTimer: (h) => { const i = timers.indexOf(h); if (i >= 0) timers.splice(i, 1); },
  });
  return { d, timers, setNow: (v) => { t = v; } };
}

test('case C: a second rebuild refused for the pause runs once when the pause ends; one timer; busy is silent', async () => {
  let runs = 0;
  const p = pacer(async () => { runs++; });
  assert.equal(p.d.request('pc1'), 'started');
  await new Promise((r) => setImmediate(r));
  assert.equal(runs, 1);
  p.setNow(5000);
  assert.equal(p.d.request('pc1'), 'deferred', 'refused for the pause: deferred, not dropped');
  assert.equal(p.timers.length, 1);
  assert.equal(p.timers[0].ms, 5000, 'the timer is the rest of the pause');
  assert.equal(p.d.request('pc1'), 'deferred');
  assert.equal(p.timers.length, 1, 'one timer only');
  p.setNow(10000);
  p.timers[0].fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(runs, 2, 'the deferred rebuild ran at the end of the pause');
});

// FREEZE-1e item 1 (case D): a rebuild that fails frees the gate; the next request after the pause runs
test('case D: a rebuild that fails does not leave the gate shut: the next request after the pause runs', async () => {
  let runs = 0;
  const p = pacer(async () => { runs++; if (runs === 1) throw new Error('no bridge'); });
  p.d.request('pc1');
  await new Promise((r) => setImmediate(r));
  p.setNow(3000);
  assert.equal(p.d.request('pc1'), 'deferred');
  p.setNow(10000);
  p.timers[0].fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(runs, 2, 'the rebuild after the failed one was not lost');
});

test('cancel drops the deferred rebuild (the call ended)', async () => {
  let runs = 0;
  const p = pacer(async () => { runs++; });
  p.d.request('pc1');
  await new Promise((r) => setImmediate(r));
  p.setNow(2000);
  p.d.request('pc1');
  p.d.cancel();
  assert.equal(p.timers.length, 0, 'no timer after cancel');
});

// FREEZE-1e item 3: a window that is hidden (minimised, in the background) gives no rVFC callbacks though frames
// decode, so the watch is paused while it is hidden; when it is shown again the count window starts over.
test('a hidden window pauses the watch; when shown again the window starts over (no stall until 2 s of nothing)', async () => {
  const c = clock();
  let stalls = 0;
  let hidden = true;
  const w = createShowWatch({
    readShown: async () => 0,
    readState: () => 'connected',
    paused: () => hidden,
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 10; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 0, 'ten seconds hidden: no stall');
  hidden = false;
  c.add(1000); await w.tick();
  c.add(1000); await w.tick();
  assert.equal(stalls, 0, 'two seconds shown: still inside the window');
  c.add(1000); await w.tick();
  assert.equal(stalls, 1, 'nothing shown for the full window after it was shown again');
});

// FREEZE-1e item 4: a still screen sends no frames and that is not a freeze. A freeze is frames that arrive and decode
// with none shown; a dead bridge is a transport that does not move and a connection that is not up. Nothing arriving
// over a connection that is up is quiet: no restart.
test('judge: frames decoded but none shown is frozen; shown moving is alive', () => {
  const prev = { shown: 5, decoded: 10, bytes: 100, connected: true };
  assert.equal(judgeBridge(prev, { shown: 5, decoded: 20, bytes: 200, connected: true }), 'frozen');
  assert.equal(judgeBridge(prev, { shown: 6, decoded: 20, bytes: 200, connected: true }), 'alive');
});

test('judge: nothing arriving over a connection that is up is quiet (a still screen), not a freeze', () => {
  const prev = { shown: 5, decoded: 10, bytes: 100, connected: true };
  assert.equal(judgeBridge(prev, { shown: 5, decoded: 10, bytes: 100, connected: true }), 'quiet');
});

test('judge: the transport not moving and the connection not up is dead', () => {
  const prev = { shown: 5, decoded: 10, bytes: 100, connected: false };
  assert.equal(judgeBridge(prev, { shown: 5, decoded: 10, bytes: 100, connected: false }), 'dead');
});

test('watch: a still screen over a connection that is up is never a stall, however long', async () => {
  const c = clock();
  let stalls = 0;
  const stats = { decoded: 10, bytes: 100 };
  const w = createShowWatch({
    readShown: async () => 5,
    readStats: async () => ({ ...stats }),
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 20; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 0, 'twenty seconds of nothing arriving on a connected bridge: no restart');
});

test('watch: frames that decode with none shown are a freeze after the window', async () => {
  const c = clock();
  let stalls = 0;
  let decoded = 10;
  const w = createShowWatch({
    readShown: async () => 5,
    readStats: async () => ({ decoded: (decoded += 30), bytes: decoded * 10 }),
    readState: () => 'connected',
    onStall: () => stalls++,
    now: c.now,
    limitMs: 2000,
  });
  for (let i = 0; i < 2; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 0, 'inside the window');
  for (let i = 0; i < 2; i++) { c.add(1000); await w.tick(); }
  assert.equal(stalls, 1, 'decoded and not shown for the whole window: a freeze');
});

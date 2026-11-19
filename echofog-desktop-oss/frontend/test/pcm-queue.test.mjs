import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { PcmQueue, pcmPlayerSource } from '../src/lib/pcm-queue.js';

const RATE = 48000;
const BLOCK = 128; // frames the audio thread takes at a time
const CHUNK = RATE / 50; // 20 ms in frames

// A fake clock: time is the frames rendered so far. A source plays a sine, 20 ms a piece; `events` says when the
// pieces reach the queue: [ms, count] means that many pieces at that moment (the UI's event queue, stalled or not).
function sine(freq, amp = 0.5) {
  let n = 0;
  return () => {
    const d = new Float32Array(CHUNK * 2);
    for (let i = 0; i < CHUNK; i++, n++) d[2 * i] = d[2 * i + 1] = amp * Math.sin((2 * Math.PI * freq * n) / RATE);
    return d;
  };
}
function run({ seconds, events, freq = 440 }) {
  const q = new PcmQueue(RATE);
  const next = sine(freq);
  const out = new Float32Array(Math.ceil((seconds * RATE) / BLOCK) * BLOCK);
  const log = []; // queued ms after each block, with the time
  const sched = events.slice().sort((a, b) => a[0] - b[0]);
  let e = 0;
  let firstSound = null;
  for (let t = 0; t * BLOCK < out.length; t++) {
    const ms = (t * BLOCK * 1000) / RATE;
    while (e < sched.length && sched[e][0] <= ms) { for (let k = 0; k < sched[e][1]; k++) q.push(next()); e++; }
    const l = out.subarray(t * BLOCK, (t + 1) * BLOCK);
    q.render(l, l);
    if (firstSound === null && l.some((v) => v !== 0)) firstSound = ms;
    log.push({ ms, queued: q.queuedMs });
  }
  return { q, out, log, firstSound };
}
// a steady source: one piece every 20 ms from `from` to `to`
const steady = (from, to) => { const ev = []; for (let m = from; m < to; m += 20) ev.push([m, 1]); return ev; };
const maxQueued = (log, from, to) => Math.max(...log.filter((x) => x.ms >= from && x.ms < to).map((x) => x.queued));
const maxStep = (out, from, to) => { let m = 0; for (let i = from; i < to; i++) m = Math.max(m, Math.abs(out[i] - out[i - 1])); return m; };

test('sound starts when 40 ms are queued, not 80', () => {
  const { firstSound } = run({ seconds: 0.5, events: steady(0, 500) });
  assert.ok(firstSound !== null);
  assert.ok(firstSound <= 45, `first sound at ${firstSound} ms`);
});

test('a steady source keeps the queue short and it does not grow', () => {
  const { log } = run({ seconds: 5, events: steady(0, 5000) });
  assert.ok(maxQueued(log, 200, 5000) <= 65, `queue ${maxQueued(log, 200, 5000)} ms`);
});

test('after a UI stall of 300 ms the queue comes back to the target at once and stays there', () => {
  // the pieces stop at 1 s and arrive together at 1.3 s: the source did not stall, the event queue did
  const ev = [...steady(0, 1000), [1300, 15], ...steady(1300 + 20, 4000)];
  const { log } = run({ seconds: 4, events: ev });
  assert.ok(maxQueued(log, 1400, 4000) <= 80, `queue ${maxQueued(log, 1400, 4000)} ms after the stall`);
  assert.ok(maxQueued(log, 1300, 4000) <= 130, 'never above the cut-in line plus a piece');
});

test('a burst of pieces while the sound plays is cut at once, to 60 ms', () => {
  const ev = [...steady(0, 1000), [1000, 8], ...steady(1020, 3000)]; // 160 ms extra at 1 s
  const { log, q } = run({ seconds: 3, events: ev });
  assert.ok(maxQueued(log, 1050, 3000) <= 80, `queue ${maxQueued(log, 1050, 3000)} ms`);
  assert.equal(q.trims, 1, 'one cut');
});

test('the cut is not a click: there is no step in the wave where the sound is dropped', () => {
  const ev = [...steady(0, 1000), [1000, 8], ...steady(1020, 3000)];
  const { out } = run({ seconds: 3, events: ev });
  const from = Math.floor((900 / 1000) * RATE), to = Math.floor((1300 / 1000) * RATE);
  // a 440 Hz sine of 0.5 moves 0.03 per sample at most; a ramp from the old sample adds ~0.5/128
  assert.ok(maxStep(out, from, to) < 0.08, `largest step ${maxStep(out, from, to)}`);
});

test('running dry fades out without a click, and the start fades in', () => {
  const { out } = run({ seconds: 2, events: steady(0, 1010), freq: 437 }); // the source ends at ~1 s, in the middle of a wave
  assert.ok(maxStep(out, 1, out.length) < 0.08, `largest step ${maxStep(out, 1, out.length)}`);
  assert.equal(out[out.length - 1], 0);
});

test('a source a tenth of a percent faster than the sound card does not grow the queue', () => {
  const ev = []; for (let m = 0; m < 60000; m += 19.98) ev.push([m, 1]);
  const { log } = run({ seconds: 60, events: ev });
  assert.ok(maxQueued(log, 1000, 60000) <= 125, `queue ${maxQueued(log, 1000, 60000)} ms`);
});

test('a queue between the lines (more than 80, less than 120 ms) drifts down by skipping a frame now and then', () => {
  const ev = [[0, 5], ...steady(20, 30000)]; // 100 ms to start with, then one piece per piece played
  const { log } = run({ seconds: 30, events: ev });
  const early = maxQueued(log, 500, 2000), late = maxQueued(log, 28000, 30000);
  assert.ok(late <= early - 10 && late <= 85, `from ${early} to ${late} ms`);
});

test('the worklet text runs where the browser runs it and plays what it is sent', () => {
  let registered = null;
  class Base { constructor() { this.port = {}; } }
  const factory = new Function('AudioWorkletProcessor', 'registerProcessor', 'sampleRate', pcmPlayerSource());
  factory(Base, (name, cls) => { registered = { name, cls }; }, RATE);
  assert.equal(registered.name, 'echofog-pcm');
  const node = new registered.cls();
  const next = sine(440);
  for (let i = 0; i < 3; i++) node.port.onmessage({ data: next() });
  const l = new Float32Array(BLOCK), r = new Float32Array(BLOCK);
  let sound = false;
  for (let i = 0; i < 20; i++) { assert.equal(node.process([], [[l, r]]), true); if (l.some((v) => v !== 0)) sound = true; }
  assert.ok(sound);
});

test('the call service plays through that queue and has no second copy of it', () => {
  const src = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
  assert.match(src, /from '\.\.\/pcm-queue\.js'/);
  assert.match(src, /new Blob\(\[pcmPlayerSource\(\)\]/);
  assert.doesNotMatch(src, /class EchofogPcm|const PCM_PLAYER/);
});

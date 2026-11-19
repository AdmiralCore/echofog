import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { jitterTarget, syncTarget, videoTarget, layerFps, smoothed, TARGET_MAX_MS } from '../src/lib/pace.js';

const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

// Numbers from STREAM-VIEW-1 / STREAM-PACE-1 (Edge 157 = WebView2 157, 1080p60 H.264, loopback):
// sound reached the page ~127 ms after the picture with the audio buffer at 30 ms and 42 ms of output latency;
// every ms of video jitterBufferTarget moved the offset by about -1 ms.

test('a clean network and no sound need no extra buffer (capture to screen stays near 40 ms)', () => {
  assert.equal(videoTarget({ jitterMs: 3, hasAudio: false }), jitterTarget(3));
  assert.ok(videoTarget({ jitterMs: 3, hasAudio: false }) <= 10);
  assert.equal(jitterTarget(0), 0);
});

test('the buffer follows the measured network jitter and has a ceiling', () => {
  assert.ok(jitterTarget(20) > jitterTarget(5));
  assert.equal(jitterTarget(20), 50);
  assert.equal(jitterTarget(1e6), 150);
  assert.equal(jitterTarget(-5), 0);
  assert.equal(jitterTarget(NaN), 0);
});

test('with sound the picture waits for it: the measured stand needs a target near 120 ms', () => {
  const t = syncTarget({ audioJbMs: 30, outLatMs: 42 });
  assert.ok(t >= 110 && t <= 135, `target ${t}`);
  assert.equal(videoTarget({ jitterMs: 3, hasAudio: true, audioJbMs: 30, outLatMs: 42 }), t);
});

test('a slower output device or a deeper audio buffer raises the picture delay by the same amount', () => {
  const a = syncTarget({ audioJbMs: 30, outLatMs: 42 });
  assert.equal(syncTarget({ audioJbMs: 50, outLatMs: 42 }) - a, 20);
  assert.equal(syncTarget({ audioJbMs: 30, outLatMs: 12 }) - a, -30);
});

test('network jitter wins when it asks for more than the sound does; nothing goes past the ceiling', () => {
  assert.equal(videoTarget({ jitterMs: 60, hasAudio: true, audioJbMs: 0, outLatMs: 0 }), Math.max(150, syncTarget({ audioJbMs: 0, outLatMs: 0 })));
  assert.equal(videoTarget({ jitterMs: 1e6, hasAudio: true, audioJbMs: 1e6, outLatMs: 1e6 }), TARGET_MAX_MS);
  assert.equal(TARGET_MAX_MS, 200, 'a picture is never held for more than 200 ms');
  assert.equal(videoTarget({ jitterMs: 3, hasAudio: true, audioJbMs: NaN, outLatMs: undefined }), videoTarget({ jitterMs: 3, hasAudio: true, audioJbMs: 0, outLatMs: 0 }));
});

test('a viewer takes the highest temporal layer that divides the screen rate evenly, else the highest one the screen can show', () => {
  assert.equal(layerFps(144, 144, [144, 72, 36]), 144);
  assert.equal(layerFps(72, 144, [144, 72, 36]), 72);
  assert.equal(layerFps(120, 60, [60, 30]), 60, '120 / 60 = 2 ticks per frame, even');
  assert.equal(layerFps(60, 144, [144, 72, 36]), 36, 'nothing divides 60: the highest layer under it');
  assert.equal(layerFps(144, 60, [60, 30]), 60, 'nothing divides 144 either: every layer is shown, no layer helps');
  assert.equal(layerFps(144, 144, [96, 72, 48]), 72, '72 divides 144, 96 does not: the even one wins over the higher one');
  assert.equal(layerFps(60, 60, [60, 30]), 60);
  assert.equal(layerFps(0, 60, [60, 30]), 60, 'an unknown screen keeps every layer');
  assert.equal(layerFps(60, 60, []), 0, 'no layers offered: nothing to pick');
});

test('the smoothing moves a fraction of the way and ignores a bad reading', () => {
  assert.equal(smoothed(10, 20, 0.5), 15);
  assert.equal(smoothed(null, 20, 0.5), 20);
  assert.equal(smoothed(10, NaN, 0.5), 10);
});

test('the call service uses these rules instead of a fixed 100 ms, and keeps its own preview at once', () => {
  const src = read('services/call.service.js');
  assert.ok(!/const PLAYOUT_MS\s*=\s*100/.test(src), 'the fixed playout target is gone');
  assert.match(src, /from '\.\.\/pace\.js'/);
  assert.match(src, /videoTarget\(/);
  assert.match(src, /startsWith\('p'\)/, 'the preview slot is not delayed');
});

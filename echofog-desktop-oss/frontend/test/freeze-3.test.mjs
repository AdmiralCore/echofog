import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { visibleTiles, renderFrame } from '../src/lib/booth.js';
import { grabFrame } from '../src/lib/frameshots.js';

// STREAM-FREEZE-3: the booth takes its pictures from the snapshot service, never from a tile's video element;
// the link that did not come back is rebuilt by the core, and the window moves onto the new bridge.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const booth = read('../src/lib/booth.js');
const service = callSource();
const stream = read('../src/lib/stores/booth.js');
const tile = read('../src/lib/components/call/StreamTile.svelte');
const freezeOne = read('./stream-freeze.test.mjs');

test('the booth does not touch a tile\'s video element', () => {
  assert.doesNotMatch(booth, /\.video\b/, 'no video property');
  assert.doesNotMatch(booth, /querySelector\(\s*'video'\s*\)/, 'no video lookup');
  assert.doesNotMatch(booth, /drawImage\(v,/, 'no drawing of a video');
  assert.match(stream, /renderFrame\(tiles, frame, \{ snaps: boothSnaps \}\)/, 'the pictures come from the snapshot service');
});

test('a tile is found by its stream, with no video element attached', () => {
  const el = {
    dataset: { stream: 'stream-1' },
    getBoundingClientRect: () => ({ width: 200, height: 100 }),
    querySelector: () => { throw new Error('the booth must not look for the video'); },
    querySelectorAll: () => [],
  };
  const root = { querySelectorAll: () => [el] };
  const tiles = visibleTiles(root);
  assert.equal(tiles.length, 1);
  assert.equal(tiles[0].key, 'stream-1');
  assert.equal('video' in tiles[0], false);
});

test('the picture drawn for a tile is the snapshot\'s, asked by the stream\'s key', async () => {
  const drawn = [];
  const ctx = {
    fillRect() {}, fillText() {}, set fillStyle(_) {}, set font(_) {}, set textBaseline(_) {}, set textAlign(_) {},
    drawImage(src) { drawn.push(src); },
  };
  const canvas = { width: 0, height: 0, getContext: () => ctx, toDataURL: () => 'data:image/png;base64,QUJD' };
  const picture = { width: 640, height: 360, name: 'snapshot' };
  const asked = [];
  const snaps = { get: async (key) => { asked.push(key); return picture; } };
  const png = await renderFrame([{ key: 'stream-1' }], { title: 't' }, { canvas, snaps });
  assert.equal(png, 'QUJD');
  assert.deepEqual(asked, ['stream-1']);
  assert.ok(drawn.includes(picture), 'the snapshot is what gets drawn');
});

test('a tile with no picture yet stays a plain tile', async () => {
  const drawn = [];
  const ctx = { fillRect() {}, fillText() {}, set fillStyle(_) {}, set font(_) {}, set textBaseline(_) {}, set textAlign(_) {}, drawImage(s) { drawn.push(s); } };
  const canvas = { width: 0, height: 0, getContext: () => ctx, toDataURL: () => 'data:image/png;base64,QUJD' };
  await renderFrame([{ key: 'stream-2' }], {}, { canvas, snaps: { get: async () => null } });
  assert.equal(drawn.length, 0);
});

test('the frame reader gives nothing for a video without a frame, and reads only the snapshot\'s way', () => {
  assert.equal(grabFrame(null), null);
  assert.equal(grabFrame({ readyState: 1, videoWidth: 640, videoHeight: 360 }), null, 'no frame yet');
  assert.equal(grabFrame({ readyState: 4, videoWidth: 0, videoHeight: 0 }), null);
});

test('the window rebuilds the link the core could not restore, and moves the tracks onto the new bridge', () => {
  assert.match(service, /async rebuildNow\(oldPc\)/);
  assert.match(service, /app\(\)\.RebuildCallBridge\(\)/, 'the core makes the new bridge');
  assert.match(service, /replaceTrack\(tracks\[role\]\)/, 'the tracks are moved');
  assert.match(service, /onFailed: \(\) => this\.rebuildBridge\(pc\)/, 'three failed tries rebuild it');
  assert.match(service, /oldPc\.close\(\)/, 'the old connection is closed after the new one answers');
});

test('the tile carries its stream ID for the snapshot service', () => {
  assert.match(tile, /data-stream=\{stream\.streamId\}/);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { cameraKey } from '../src/lib/booth.js';

// FREEZE-3c G3 (acceptance of 792): a participant's camera is a MediaStream, which has an id and no streamId.
// The photo booth finds the picture by the tile's data-stream, so the key must be the stream's id.
const tile = readFileSync(new URL('../src/lib/components/call/ParticipantTile.svelte', import.meta.url), 'utf8');

// the shape of a real MediaStream: an id, the track getters, no streamId
const mediaStreamLike = {
  id: 'f3a9c1d2-5b7e-4c10-9a8b-0d1e2f3a4b5c',
  active: true,
  getTracks() { return []; },
  getVideoTracks() { return []; },
  getAudioTracks() { return []; },
};

test('the booth key of a camera is the MediaStream id', () => {
  assert.equal(cameraKey(mediaStreamLike), 'f3a9c1d2-5b7e-4c10-9a8b-0d1e2f3a4b5c');
});

test('no camera, no key', () => {
  assert.equal(cameraKey(null), '');
  assert.equal(cameraKey(undefined), '');
});

test('the participant tile marks itself with that key', () => {
  assert.match(tile, /data-stream=\{cameraKey\(camera\)\}/);
});

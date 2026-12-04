import { test } from 'node:test';
import assert from 'node:assert/strict';
import { CLIPS, selectClips } from './pic-m-sweep.mjs';

test('the clips with real content are known to the sweep', () => {
  for (const c of ['game3d', 'chat', 'video']) assert.ok(CLIPS.includes(c), c);
});

test('--only takes a list and keeps the order of the table', () => {
  assert.deepEqual(selectClips(''), CLIPS);
  assert.deepEqual(selectClips('dark,game3d'), ['game3d', 'dark']);
  assert.throws(() => selectClips('game3d,nothing'), /nothing/);
});

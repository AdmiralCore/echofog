import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// FREEZE-3c, found by the acceptance of FREEZE-3/3b (G3, G4, G5). Source checks: the wiring is what these name.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const service = callSource();
const tile = read('../src/lib/components/call/ParticipantTile.svelte');
const rebuild = () => service.slice(service.indexOf('async rebuildNow('), service.indexOf('/** The person pressed retry on a failed link. */'));

// G3: the booth finds a participant's camera by its stream ID, so the participant's tile carries it
test('a participant tile carries its camera key (the MediaStream id) for the photo booth', () => {
  assert.match(tile, /data-stream=\{cameraKey\(camera\)\}/);
});

// G4: a call that ends while the bridge is being rebuilt is not joined again by the rebuild
test('after each await the rebuild checks that it is still the same call; a late connection is closed, not kept', () => {
  const r = rebuild();
  assert.match(r, /const gen = this\.callGen/, 'the call is named before the first await');
  assert.match(r, /if \(this\.callGen !== gen\)/, 'checked after the awaits');
  assert.match(r, /if \(err instanceof CallEnded \|\| this\.callGen !== gen\)/, 'the catch leaves a call that ended alone');
  assert.ok(r.indexOf('if (err instanceof CallEnded') < r.indexOf('this.pc = oldPc;'), 'before the old connection is put back');
  assert.match(service, /this\.callGen = \(this\.callGen \|\| 0\) \+ 1;/, 'leaving a call moves the call number on');
});

// G5: the sender quality of the camera and the shared screen is set again on the new senders
test('the rebuilt senders get the quality of the camera and of the shared screen again', () => {
  const r = rebuild();
  assert.match(r, /applySenderQuality\(this\.tx\.camera\.sender/, 'the camera');
  assert.match(r, /applySenderQuality\(this\.tx\.screen\.sender/, 'the shared screen');
});

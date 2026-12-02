import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { rates } from '../src/lib/services/streamrates.js';
import { rowOf, toObjects, COLUMNS } from '../src/lib/services/streamlog2.js';

// PIC-KF-0: the IDR frames the encoder really made (with their size) and the key picture requests of the
// core by reason, next to what the core served for viewers (keyframesServed).

const snap = (at, browser, node) => ({ at, browser, node: node || {}, audio: {} });

test('the IDR frames of the encoder and their size are per-second columns', () => {
  const a = snap(0, { keyframes: 10, keyBytes: 1_000_000 });
  const b = snap(1000, { keyframes: 12, keyBytes: 1_222_000 });
  const r = rates(a, b, true);
  assert.equal(r.encKeyframes, 2);
  assert.equal(r.encKeyKB, 222);
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  assert.equal(o['enc.keyframes'], 2);
  assert.equal(o['enc.keyKB'], 222);
});

test('an encoder that does not report keyframes leaves the cells empty, not 0', () => {
  const r = rates(snap(0, { bytes: 0 }), snap(1000, { bytes: 10 }), true);
  assert.equal(r.encKeyframes, null);
  assert.equal(r.encKeyKB, null);
});

test('a quiet second has 0 IDR frames, not an empty cell', () => {
  const r = rates(snap(0, { keyframes: 5, keyBytes: 500 }), snap(1000, { keyframes: 5, keyBytes: 500 }), true);
  assert.equal(r.encKeyframes, 0);
  assert.equal(r.encKeyKB, 0);
});

test('the core\'s requests by reason are per-second columns; served for viewers is a total under its new name', () => {
  const a = snap(0, {}, { keyAskViewer: 1, keyAskRewind: 10, keyAskUser: 0, keyframesServed: 3 });
  const b = snap(1000, {}, { keyAskViewer: 1, keyAskRewind: 11, keyAskUser: 1, keyframesServed: 4 });
  const r = rates(a, b, true);
  assert.equal(r.keyframesServed, 4);
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  assert.equal(o['enc.askViewer'], 0);
  assert.equal(o['enc.askRewind'], 1);
  assert.equal(o['enc.askUser'], 1);
  assert.equal(o['enc.keyframesServed'], 4);
  assert.ok(!COLUMNS.includes('enc.keyframesTotal'), 'the old name is gone');
});

test('the window passes the encoder\'s IDR totals on and the tile reads the renamed field', () => {
  const svc = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
  assert.match(svc, /keyframes: n\.keyframes, keyBytes: n\.keyBytes/);
  const tile = readFileSync(new URL('../src/lib/components/call/StreamStats.svelte', import.meta.url), 'utf8');
  assert.match(tile, /now\.keyframesServed/);
});

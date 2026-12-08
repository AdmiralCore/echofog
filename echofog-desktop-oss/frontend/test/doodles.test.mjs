import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  encodePoints, decodePoints, encodeDoodle, parseDoodle,
  newDraft, beginStroke, extendStroke, endStroke,
  doodleEditFrames, doodleIsRef,
  GRID_W, GRID_H, MAX_META, MAX_LAYERS, MAX_STROKES, MAX_STROKE_POINTS,
} from '../src/lib/doodles.js';
import {
  doodleLayers, doodleTimeline, doodleFrame, doodleNextLayer,
  autoPlayAllowed, reducedMotionPreferred,
} from '../src/lib/stores/feed.js';

const pts = (n, step = 10) => Array.from({ length: n }, (_, i) => ({ t: i * step, x: (i * 37) % GRID_W, y: (i * 53) % GRID_H, p: 128 }));
const stroke = (points, over = {}) => ({ t: points[0]?.t || 0, w: 6, c: 2, tool: 'pen', ...over, points });
const layer = (id, n, { base = '', strokes } = {}) => ({ id, meta: encodeDoodle({ base, layer: n, strokes: strokes || [stroke(pts(3))] }) });

test('points survive the delta encoding', () => {
  // the example of docs/protocol/v2/doodles.md §10: the client and the document agree
  assert.equal(encodePoints([{ t: 0, x: 8, y: 0, p: 128 }, { t: 1, x: 32, y: 0, p: 128 }]), 'ABAAgAICMAAA');
  const cases = [
    [{ t: 0, x: 0, y: 0, p: 0 }],
    [{ t: 0, x: 8, y: 0, p: 128 }, { t: 1, x: 32, y: 0, p: 128 }],
    [{ t: 5, x: 1000, y: 700, p: 255 }, { t: 5, x: 900, y: 600, p: 1 }, { t: 9000, x: 0, y: 0, p: 128 }],
  ];
  for (const want of cases) assert.deepEqual(decodePoints(encodePoints(want)), want);
  assert.throws(() => decodePoints('!'));
  assert.throws(() => decodePoints('AAAA'));
});

test('unknown and broken metadata is plain text', () => {
  for (const meta of ['', '{"tone":"shout"}', 'fogcall2:{"v":1}', '{"doodle":null}', 'not json']) {
    assert.equal(parseDoodle(meta), null, meta);
  }
});

test('a layer round-trips and carries its points', () => {
  const meta = encodeDoodle({ base: 'a'.repeat(32), layer: 2, strokes: [stroke(pts(5))] });
  const d = parseDoodle(meta);
  assert.equal(d.layer, 2);
  assert.equal(d.base, 'a'.repeat(32));
  assert.equal(d.strokes.length, 1);
  assert.deepEqual(d.strokes[0].points, pts(5));
  assert.ok(meta.length <= MAX_META);
});

test('the limits are refused, not truncated silently', () => {
  const bad = [
    { v: 2, layer: 0, strokes: [stroke(pts(1))] },
    { v: 1, layer: MAX_LAYERS, base: 'a'.repeat(32), strokes: [stroke(pts(1))] },
    { v: 1, layer: 1, strokes: [stroke(pts(1))] }, // an edit without base
    { v: 1, layer: 0, strokes: [stroke(Array.from({ length: MAX_STROKE_POINTS + 1 }, (_, i) => ({ t: i, x: 1, y: 1, p: 128 })))] },
    { v: 1, layer: 0, strokes: Array.from({ length: MAX_STROKES + 1 }, (_, i) => stroke([{ t: i, x: 1, y: 1, p: 128 }])) },
    { v: 1, layer: 0, strokes: [stroke([{ t: 0, x: GRID_W, y: 0, p: 128 }])] },
    { v: 1, layer: 0, strokes: [stroke([{ t: 5, x: 1, y: 1, p: 128 }, { t: 4, x: 2, y: 2, p: 128 }])] },
    { v: 1, layer: 0, strokes: [stroke([{ t: 0, x: 1, y: 1, p: 128 }], { c: 12 })] },
  ];
  for (const d of bad) assert.equal(parseDoodle(JSON.stringify({ doodle: d })), null, JSON.stringify(d).slice(0, 80));
});

test('layers are ordered the same on two independent reads', () => {
  const root = 'a1'.repeat(16);
  const made = [layer(root, 0), layer('c3', 2, { base: root }), layer('c1', 1, { base: root }), layer('c2', 2, { base: root })];
  const read = (list) => doodleLayers(list.map((m) => ({ ...m })), root).map((l) => l.id);
  const one = read(made);
  const two = read([made[2], made[3], made[1], made[0]]);
  assert.deepEqual(one, [root, 'c1', 'c2', 'c3']);
  assert.deepEqual(two, one);
  assert.equal(doodleNextLayer(doodleLayers(made, root)), 3);
  assert.equal(doodleNextLayer(Array.from({ length: MAX_LAYERS }, (_, i) => ({ layer: i }))), 0);
});

test('a real canvas sequence keeps the stroke starts and plays them in order', () => {
  // the pointer sequence of one drawing: two strokes, the second after a pause. These are the
  // same calls Doodle.svelte makes on pointerdown/move/up, in wall-clock order.
  const draft = newDraft(5000);
  beginStroke(draft, { at: 5000, x: 40, y: 60, color: 2 });
  extendStroke(draft, { at: 5120, x: 140, y: 160 });
  extendStroke(draft, { at: 5300, x: 240, y: 260 });
  endStroke(draft);
  beginStroke(draft, { at: 5900, x: 300, y: 320, color: 6 });
  extendStroke(draft, { at: 6040, x: 500, y: 420 });
  endStroke(draft);

  assert.deepEqual(draft.strokes.map((s) => s.t), [0, 900], 't is the start of the stroke, from the start of the drawing');
  assert.deepEqual(draft.strokes.map((s) => s.points.map((p) => p.t)), [[0, 120, 300], [900, 1040]]);

  const id = 'a'.repeat(32);
  const meta = encodeDoodle({ layer: 0, strokes: draft.strokes });
  const read = () => doodleLayers([{ id, meta }], id)[0].doodle.strokes;
  const first = read();
  const second = read(); // a second client reading the same message
  assert.deepEqual(first, second);
  assert.deepEqual(first.map((s) => s.t), [0, 900]);
  assert.deepEqual(first.map((s) => s.points.map((p) => p.t - s.t)), [[0, 120, 300], [0, 140]]);

  // the picture grows in the order it was drawn: the second stroke does not start early
  const layers = doodleLayers([{ id, meta }], id);
  const at = (ms) => doodleFrame(layers, ms)[0].strokes.map((s) => s.visible);
  assert.deepEqual(at(50), [1, 0]);
  assert.deepEqual(at(600), [3, 0]);
  assert.deepEqual(at(950), [3, 1]);
  assert.deepEqual(at(1100), [3, 2]);
  assert.deepEqual(at(5000), [3, 2]);
});

test('a ref layer is a note, not an empty canvas', () => {
  // this version cannot fetch the file: the layer carries no strokes and must never be painted
  // as a blank canvas, nor be offered for an edit
  const meta = JSON.stringify({ doodle: { v: 1, layer: 0, ref: { id: 't1', name: 'doodle.fogd', size: 12345, root: 'ab' } } });
  const d = parseDoodle(meta);
  assert.ok(d, 'the ref layer is recognised');
  assert.equal(d.ref.name, 'doodle.fogd');
  assert.deepEqual(d.strokes, []);
  assert.equal(doodleIsRef(d), true);
  const drawn = parseDoodle(encodeDoodle({ layer: 0, strokes: [stroke(pts(1))] }));
  assert.equal(doodleIsRef(drawn), false);
  // a ref layer yields no frames: there is nothing to paint or play
  const frames = doodleFrame([{ id: 'a'.repeat(32), layer: 0, doodle: d }], 1000);
  assert.deepEqual(frames[0].strokes, []);
});

test('the editor paints the lower layers under the new one and keeps the original', () => {
  const root = 'a'.repeat(32);
  const rootMeta = encodeDoodle({ layer: 0, strokes: [stroke(pts(3))] });
  const editMeta = encodeDoodle({ base: root, layer: 1, strokes: [stroke([{ t: 0, x: 7, y: 8, p: 128 }, { t: 40, x: 9, y: 10, p: 128 }])] });
  const chain = doodleLayers([{ id: root, meta: rootMeta }, { id: 'b'.repeat(32), meta: editMeta }], root);
  const mine = [stroke([{ t: 0, x: 500, y: 500, p: 128 }])];
  const frames = doodleEditFrames(chain, 2, mine);
  assert.deepEqual(frames.map((f) => f.layer), [0, 1, 2], 'the layers are painted in the order of the chain');
  assert.equal(frames[0].strokes.length, 1, 'the original is visible under the new stroke');
  assert.equal(frames[1].strokes.length, 1, 'so is the previous edit');
  assert.equal(frames[2].strokes.length, 1, 'and the layer being drawn');
  assert.deepEqual(frames[0].strokes[0].stroke.points, pts(3));
  assert.equal(frames[0].strokes[0].visible, 3);
  // a half-loaded history arrives in another order: the editor still paints lower layers first
  assert.deepEqual(doodleEditFrames([chain[1], chain[0]], 2, mine).map((f) => f.layer), [0, 1, 2]);
  // the edit is a new layer: the bytes of the original message did not change
  assert.equal(rootMeta, encodeDoodle({ layer: 0, strokes: [stroke(pts(3))] }));
  assert.equal(parseDoodle(editMeta).base, root);
  assert.equal(parseDoodle(editMeta).layer, 1);
});

test('automatic playback is off when either reduce-motion switch is on', () => {
  assert.equal(autoPlayAllowed(false, false), true);
  assert.equal(autoPlayAllowed(true, false), false, 'the system setting alone is enough');
  assert.equal(autoPlayAllowed(false, true), false, 'so is the switch in the settings');
  assert.equal(autoPlayAllowed(true, true), false);
});

test('playback is deterministic and respects the layer pauses', () => {
  const root = 'a1'.repeat(16);
  const a = layer(root, 0, { strokes: [stroke([{ t: 0, x: 1, y: 1, p: 128 }, { t: 100, x: 2, y: 2, p: 128 }])] });
  const b = layer('b', 1, { base: root, strokes: [stroke([{ t: 0, x: 3, y: 3, p: 128 }, { t: 50, x: 4, y: 4, p: 128 }])] });
  const layers = doodleLayers([a, b], root);
  assert.deepEqual(doodleTimeline(layers).frames.map((f) => f.offset), [0, 400]);
  const at = (ms) => doodleFrame(layers, ms).map((f) => f.strokes.map((s) => s.visible));
  assert.deepEqual(at(50), [[1], [0]]);
  assert.deepEqual(at(450), [[2], [2]]);
  assert.deepEqual(at(450), at(450));
  assert.equal(autoPlayAllowed(true), false);
  assert.equal(autoPlayAllowed(false), true);
  assert.equal(typeof reducedMotionPreferred(), 'boolean');
});

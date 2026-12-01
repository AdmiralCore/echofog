import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { toneEffect, splitGraphemes, smoothPath, taperWidth, commentLetters } from '../src/lib/overlay.js';
import { TONES } from '../src/lib/tones.js';
import { toneGlyph } from '../src/lib/toneglyphs.js';

// STREAM-FX-1 (804): the look of comments and strokes. Only what the client draws changes; the wire does not.

test('each of the nine tones has its own animation class, an unknown tone none', () => {
  const classes = TONES.map((t) => toneEffect(t));
  assert.equal(TONES.length, 9);
  for (const c of classes) assert.ok(c.startsWith('fx-'), c);
  assert.equal(new Set(classes).size, 9, 'no two tones share an animation');
  assert.equal(toneEffect('nope'), '');
  assert.equal(toneEffect(''), '');
});

test('splitGraphemes does not tear an emoji apart', () => {
  assert.deepEqual(splitGraphemes('ха🙂ха'), ['х', 'а', '🙂', 'х', 'а']);
  assert.equal(splitGraphemes('👨‍👩‍👧').length, 1, 'a family emoji is one grapheme');
  assert.deepEqual(splitGraphemes(''), []);
});

test('smoothPath keeps the first and the last point, for 2 and for 24 points', () => {
  for (const n of [2, 24]) {
    const pts = Array.from({ length: n }, (_, i) => ({ x: i * 10, y: (i % 3) * 7 }));
    const out = smoothPath(pts);
    assert.deepEqual(out[0], pts[0], `first kept (${n})`);
    assert.deepEqual(out[out.length - 1], pts[n - 1], `last kept (${n})`);
    assert.ok(out.length >= n, 'at least as many segments');
  }
});

test('taperWidth: the ends are thinner than the middle', () => {
  const w = 10;
  assert.ok(taperWidth(0, 20, w) < taperWidth(10, 20, w));
  assert.ok(taperWidth(19, 20, w) < taperWidth(10, 20, w));
  assert.ok(taperWidth(10, 20, w) <= w, 'never wider than the pen');
  assert.ok(taperWidth(0, 1, w) > 0, 'a single point still has a width');
});

test('every tone has a glyph: a valid inline svg with no outside reference', () => {
  for (const t of TONES) {
    const g = toneGlyph(t);
    assert.match(g, /^<svg[\s>]/, t);
    assert.match(g, /<\/svg>\s*$/, t);
    assert.doesNotMatch(g, /href|xlink|https?:|<image|<script|<foreignObject/i, t);
  }
  assert.equal(toneGlyph('nope'), '', 'an unknown tone has no glyph');
});

// 1b: every letter is an inline-block of its own, where a plain space has no width
test('a comment keeps its spaces: no letter box holds a collapsible space', () => {
  const letters = commentLetters('это был  бой');
  assert.equal(letters.length, 12);
  for (const { ch } of letters) assert.doesNotMatch(ch, /^[ \t]+$/, 'a plain space would be drawn with no width');
  assert.equal(letters.map((l) => l.ch).join('').replace(/\u00a0/g, ' '), 'это был  бой');
  assert.match(overlaySource(), /commentLetters\(e\.text\)/, 'the running comment is built from these letters');
});

// the component's own source: what only CSS or its wiring can say is checked here (there is no DOM in these tests)
const overlaySource = () => readFileSync(new URL('../src/lib/components/call/StageOverlay.svelte', import.meta.url), 'utf8');
const cssRules = (selectorPart) => overlaySource().split('<style>')[1].split('\n').filter((l) => l.includes(selectorPart) && l.includes('{'));

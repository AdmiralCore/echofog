import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { toneEffect, splitGraphemes, smoothPath, taperWidth, commentLetters, previewEffect } from '../src/lib/overlay.js';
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

// 1b: shout must be readable on a dark picture, and an emoji must keep its colours
test('shout is readable: emoji are not clipped into the gradient, the letters have a light edge and a shadow', () => {
  assert.deepEqual(commentLetters('да🙂!').map((l) => l.emoji), [false, false, true, false]);
  const fill = cssRules('.fx-shout .g').find((l) => l.includes('color: transparent'));
  assert.ok(fill, 'the gradient rule');
  assert.match(fill, /:not\(\.em\)/, 'an emoji is not made transparent');
  assert.match(fill, /text-shadow:\s*none/, 'the dark shadow of .dm is not painted over the gradient');
  const edge = cssRules('.fx-shout .g').find((l) => l.includes('::before'));
  assert.ok(edge, 'a layer behind each letter');
  assert.match(edge, /-webkit-text-stroke:[^;]*#f/i, 'a light edge');
  assert.match(edge, /text-shadow:[^;]*rgba\(0, 0, 0/, 'a dark shadow around it');
  assert.match(edge, /z-index:\s*-1/);
  assert.doesNotMatch(edge, /filter|animation/);
});

// 1b: under reduced motion nothing in the tone list moves (the app's global rule only shortens, it does not stop)
test('under reduced motion the previews of the tones have no animation class', () => {
  for (const t of TONES) {
    assert.equal(previewEffect(t, true), '', t);
    assert.equal(previewEffect(t, false), toneEffect(t), t);
  }
  const previews = overlaySource().split('\n').filter((l) => l.includes("'pv '"));
  assert.equal(previews.length, 1);
  assert.match(previews[0], /previewEffect\(code, still\)/, 'the list asks with the view\'s own still');
});

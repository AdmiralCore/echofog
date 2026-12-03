import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { splitGraphemes, smoothPath, taperWidth } from '../src/lib/overlay.js';
import { toneCss, toneGlyph, toneUnits } from '../src/lib/toneregistry.js';
import { TONES } from '../src/lib/tones.js';

// STREAM-FX-1 (804): the look of comments and strokes. Only what the client draws changes; the wire does not.

test('each tone has its own movement, an unknown tone none', () => {
  const css = toneCss();
  assert.equal(TONES.length, 9);
  for (const t of TONES) assert.match(css, new RegExp(`\.tone-text\.tone-${t}\.anim \.[gw][^{]*\{ animation: tone-${t} `), t);
  assert.doesNotMatch(css, /tone-nope/);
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

const letters = (text) => toneUnits([{ text }])[0].chunks;

// 1b: every letter is an inline-block of its own, where a plain space has no width, so no box holds a space
test('a comment keeps its spaces: no letter box holds a collapsible space', () => {
  const chunks = letters('это был  бой');
  assert.equal(chunks.map((c) => c.space ?? c.word.map((g) => g.ch).join('')).join(''), 'это был  бой');
  for (const c of chunks) if (c.word) for (const { ch } of c.word) assert.doesNotMatch(ch, /\s/);
});

const rules = (part) => toneCss().split(String.fromCharCode(10)).filter((l) => l.includes(part) && l.includes('{'));

// 1b: shout must be readable on a dark picture, and an emoji must keep its colours
test('shout is readable: emoji are not clipped into the gradient, the letters have a light edge and a shadow', () => {
  assert.deepEqual(letters('да🙂!')[0].word.map((l) => l.emoji), [false, false, true, false]);
  const fill = rules('tone-shout .g').find((l) => l.includes('color: transparent'));
  assert.ok(fill, 'the gradient rule');
  assert.match(fill, /:not\(\.em\)/, 'an emoji is not made transparent');
  assert.match(fill, /text-shadow:\s*none/, 'the dark shadow of the comment is not painted over the gradient');
  const edge = rules('::before').find((l) => l.includes('tone-shout.video'));
  assert.ok(edge, 'a layer behind each letter over the video');
  assert.match(edge, /-webkit-text-stroke:[^;]*#f/i, 'a light edge');
  assert.match(edge, /text-shadow:[^;]*rgba\(0, 0, 0/, 'a dark shadow around it');
  assert.match(edge, /z-index:\s*-1/);
  assert.doesNotMatch(edge, /filter|animation/);
});

// 1b: under reduced motion nothing in the tone list moves (the app's global rule only shortens, it does not stop)
test('under reduced motion the previews of the tones do not move', () => {
  const src = readFileSync(new URL('../src/lib/components/call/StageOverlay.svelte', import.meta.url), 'utf8');
  assert.match(src, /<ToneText tone=\{code\} text="Aa" video \{still\}/, 'the list asks with its own still');
  assert.match(toneCss(), /\.tone-text\.still[^{]*\{ animation: none !important; \}/);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { TONES } from '../src/lib/tones.js';
import { TONE_REGISTRY, toneLabelKey, toneGlyph, toneStyle, toneStyleString, toneCss, toneUnits } from '../src/lib/toneregistry.js';
import { watchToneVisible } from '../src/lib/tonevisible.js';
import chats from '../src/lib/i18n/ns/chats.js';

// TONES-ONE-1 (825): one source of the look of the tones for the chat, the stream and the call. The wire is unchanged.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const NINE = ['whisper', 'shout', 'cry', 'sad', 'scared', 'joy', 'sarcasm', 'love', 'mystic'];

test('the registry is the list of tones: TONES comes from it and the codes of the spec are in it', () => {
  assert.deepEqual(TONE_REGISTRY.map((t) => t.name), TONES);
  assert.deepEqual([...TONES].sort(), [...NINE].sort());
  assert.match(src('tones.js'), /TONE_REGISTRY\.map\(/, 'the list is not written a second time');
});

test('registry and translations match in both languages: no tone without a word, no word without a tone', () => {
  const names = TONE_REGISTRY.map((t) => t.name);
  assert.ok(names.length >= 9);
  for (const lang of ['en', 'ru']) {
    for (const name of names) assert.ok(chats[lang][toneLabelKey(name)], `${lang} ${name}`);
    const words = Object.keys(chats[lang]).filter((k) => k.startsWith('chats.tone.') && !['chats.tone.none', 'chats.tone.quick'].includes(k));
    assert.deepEqual(words.sort(), names.map(toneLabelKey).sort(), lang);
  }
});

test('every entry is complete: glyph, look and movement in one record', () => {
  assert.ok(TONE_REGISTRY.length >= 9);
  const looks = new Set();
  const moves = new Set();
  for (const e of TONE_REGISTRY) {
    assert.match(toneGlyph(e.name), /^<svg[\s>][\s\S]*<\/svg>$/, e.name);
    assert.doesNotMatch(toneGlyph(e.name), /href|https?:|<script|<image/i, e.name);
    assert.ok(Object.keys(toneStyle(e.name)).length > 0, e.name);
    looks.add(JSON.stringify(toneStyle(e.name)));
    assert.ok(e.frames && e.run, e.name);
    moves.add(e.frames + e.run);
  }
  assert.equal(looks.size, TONE_REGISTRY.length);
  assert.equal(moves.size, TONE_REGISTRY.length, 'no two tones move alike');
  assert.equal(toneGlyph('opera'), '');
  assert.deepEqual(toneStyle('opera'), {});
});

test('the style sheet is made from the registry: a new entry brings its own look and movement', () => {
  const css = toneCss();
  for (const e of TONE_REGISTRY) {
    assert.match(css, new RegExp(`@keyframes tone-${e.name}\\b`), e.name);
    assert.match(css, new RegExp(`\\.tone-text\\.tone-${e.name}\\.anim [^{]*\\{[^}]*animation:\\s*tone-${e.name} `), e.name);
  }
  const extra = { name: 'opera', glyph: '<svg></svg>', style: { color: '#123456' }, frames: '0%{opacity:1}', run: '1s linear infinite' };
  const more = toneCss([...TONE_REGISTRY, extra]);
  assert.match(more, /@keyframes tone-opera\b/);
  assert.match(more, /\.tone-text\.tone-opera\.anim/);
});

test('without motion nothing moves: the still class and the system setting', () => {
  const css = toneCss();
  assert.match(css, /\.tone-text\.still[^{]*\{[^}]*animation:\s*none\s*!important/);
  const media = css.slice(css.indexOf('@media (prefers-reduced-motion: reduce)'));
  assert.match(media, /animation:\s*none\s*!important/);
  // the block of the message never moves: only what is inside it
  assert.doesNotMatch(css, /@keyframes[^@]*\b(top|left|margin|height|width)\s*:/);
});

test('the look keeps its colour readable on a theme surface and plain on the video', () => {
  assert.match(toneStyleString('joy', 'video'), /color:\s*#[0-9a-f]{6}/i);
  assert.doesNotMatch(toneStyleString('joy', 'video'), /color-mix/);
  assert.match(toneStyleString('joy', 'chat'), /color:\s*color-mix\(in srgb, #[0-9a-f]{6} \d+%, var\(--text\)\)/i);
  assert.match(toneStyleString('shout', 'chat'), /font-size:\s*[\d.]+em/);
  assert.equal(toneStyleString('opera', 'chat'), '');
});

const flat = (units) => units.map((p) => p.chunks.map((c) => c.space ?? c.word.map((g) => g.ch).join('')).join('')).join('');

test('the text is cut into letters grouped by words and stays whole', () => {
  const parts = [{ text: 'это был  бой, ' }, { text: 'https://a.example', href: 'https://a.example', title: 'a.example' }, { text: ' 🙂\nда', mark: true }];
  const units = toneUnits(parts);
  assert.equal(flat(units), parts.map((p) => p.text).join(''), 'nothing is lost or added');
  assert.equal(units[1].href, 'https://a.example');
  assert.equal(units[1].title, 'a.example');
  assert.equal(units[2].mark, true);
  const letters = units.flatMap((p) => p.chunks).filter((c) => c.word).flatMap((c) => c.word);
  assert.ok(letters.every((g) => g.ch.trim() && Number.isInteger(g.i)), 'spaces stay outside the letter boxes');
  assert.deepEqual(letters.map((g) => g.i), letters.map((_, i) => i), 'the stagger counts the letters across the parts');
  assert.equal(letters.find((g) => g.ch === '🙂').emoji, true);
  assert.equal(letters[0].emoji, false);
});

test('a long text is not cut into thousands of boxes', () => {
  const boxes = (s) => toneUnits([{ text: s }])[0].chunks.filter((c) => c.word).flatMap((c) => c.word).length;
  assert.equal(boxes('ха '.repeat(20)), 40, 'a short text: every letter');
  assert.equal(boxes('слово '.repeat(40)), 40, 'a long text: a box for each word');
  assert.equal(boxes('слово '.repeat(2000)), 1, 'a huge text: one box');
  assert.equal(flat(toneUnits([{ text: 'слово '.repeat(2000) }])), 'слово '.repeat(2000));
});

class FakeIO {
  static all = [];
  constructor(cb) { this.cb = cb; this.nodes = new Set(); this.dead = false; FakeIO.all.push(this); }
  observe(n) { this.nodes.add(n); }
  unobserve(n) { this.nodes.delete(n); }
  disconnect() { this.dead = true; this.nodes.clear(); }
}

test('one observer says which tones are on screen; the newest answer wins; it ends with the last node', () => {
  const had = globalThis.IntersectionObserver;
  globalThis.IntersectionObserver = FakeIO;
  try {
    const a = {}, b = {};
    const seen = { a: [], b: [] };
    const offA = watchToneVisible(a, (v) => seen.a.push(v));
    const offB = watchToneVisible(b, (v) => seen.b.push(v));
    assert.equal(FakeIO.all.length, 1, 'one observer for all the messages');
    const io = FakeIO.all[0];
    assert.deepEqual([...io.nodes], [a, b]);
    assert.deepEqual(seen.a, [], 'nothing is said to move before the observer answered');
    io.cb([{ target: a, isIntersecting: true }, { target: b, isIntersecting: true }, { target: a, isIntersecting: false }]);
    assert.deepEqual(seen.a, [false]);
    assert.deepEqual(seen.b, [true]);
    offA();
    assert.deepEqual([...io.nodes], [b]);
    assert.equal(io.dead, false);
    offB();
    assert.equal(io.dead, true);
    watchToneVisible(a, () => {})();
    assert.equal(FakeIO.all.length, 2, 'a new one after the last has ended');
  } finally {
    globalThis.IntersectionObserver = had;
  }
});

test('without an observer every tone counts as on screen', () => {
  const had = globalThis.IntersectionObserver;
  delete globalThis.IntersectionObserver;
  try {
    const seen = [];
    watchToneVisible({}, (v) => seen.push(v))();
    assert.deepEqual(seen, [true]);
  } finally {
    globalThis.IntersectionObserver = had;
  }
});

test('one component draws a tone in the chat, in the comments over the stream and in both tone lists', () => {
  assert.ok(existsSync(new URL('../src/lib/components/ToneText.svelte', import.meta.url)));
  const tone = src('components/ToneText.svelte');
  assert.match(tone, /watchToneVisible\(/, 'only what is on screen moves');
  assert.match(tone, /toneUnits\(/);
  assert.match(tone, /toneCss\(/);
  const bubble = src('features/chat/MessageBubble.svelte');
  assert.match(bubble, /<ToneText\b[^>]*still=\{reduced\}/);
  const overlay = src('components/call/StageOverlay.svelte');
  assert.match(overlay, /new ToneText\(/, 'the running comment');
  assert.match(overlay, /<ToneText\b[^>]*video[^>]*still\b/, 'the still lines');
  assert.match(overlay, /<ToneText\b[^>]*text="Aa"/, 'the preview in the list');
  assert.match(overlay, /\$destroy\(\)/, 'a comment that has left is taken apart');
  const composer = src('features/chat/Composer.svelte');
  assert.match(composer, /<ToneText\b[^>]*tone=\{it\.tone\}/, 'a live preview of every tone in the chat menu');
  assert.match(composer, /toneGlyph\(/);
  assert.match(src('components/ui/Menu.svelte'), /<slot name="item"/);
});

test('the looks live in one place only', () => {
  for (const f of ['features/chat/MessageBubble.svelte', 'components/call/StageOverlay.svelte']) {
    const style = src(f).split('<style>')[1] || '';
    assert.doesNotMatch(style, /\.tone-(whisper|shout|cry|sad|scared|joy|sarcasm|love|mystic|hearts)\b|\.fx-(joy|shout|cry|sad|scared|whisper|sarcasm|love|mystic)\b|@keyframes[^{]*(fx-|tone-)/, f);
  }
  assert.ok(!existsSync(new URL('../src/lib/toneglyphs.js', import.meta.url)), 'the glyphs moved into the registry');
  assert.doesNotMatch(src('overlay.js'), /TONE_STYLE|TONE_FX/);
});

test('a shout does not move the box of a letter: its light edge stays behind the fire', () => {
  const css = toneCss();
  assert.doesNotMatch(css, /\.tone-text\.tone-shout\.anim \.g\b[^{]*\{/, 'a moving letter paints its edge over its own gradient');
  assert.match(css, /\.tone-text\.tone-shout\.anim \.w[^{]*\{[^}]*animation: tone-shout /, 'the word shakes instead');
});

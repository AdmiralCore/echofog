import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, mount, unmountAll, byClass, flush } from './ui-harness.mjs';

// TONES-ONE-1, after the acceptance (785): what moves on the screen and what stands still, on the real component.

installDom();
const io = [];
globalThis.IntersectionObserver = class {
  constructor(cb) { this.cb = cb; this.nodes = new Set(); io.push(this); }
  observe(n) { this.nodes.add(n); }
  unobserve(n) { this.nodes.delete(n); }
  disconnect() { this.nodes.clear(); }
  say(node, isIntersecting) { this.cb([{ target: node, isIntersecting }]); flush(); }
};
const real = {
  '../toneregistry.js': await import('../src/lib/toneregistry.js'),
  '../tones.js': await import('../src/lib/tones.js'),
  '../tonevisible.js': await import('../src/lib/tonevisible.js'),
};
globalThis.__stub = (spec) => real[spec];
const { default: ToneText } = await import('../src/lib/components/ToneText.svelte');

const shown = (props) => {
  const v = mount(ToneText, { tone: 'joy', text: 'hi', glyph: false, ...props });
  return { ...v, node: byClass(v.target, 'tone-text')[0] };
};

test('a toned message moves only while it is on the screen', () => {
  const v = shown({});
  assert.ok(v.node.cls.has('idle') && !v.node.cls.has('anim'), 'nothing moves before the observer has answered');
  const seen = io.at(-1);
  assert.ok(seen?.nodes.has(v.node), 'the component asks to be watched');
  seen.say(v.node, true);
  assert.ok(v.node.cls.has('anim') && !v.node.cls.has('idle'), 'on the screen');
  seen.say(v.node, false);
  assert.ok(v.node.cls.has('idle') && !v.node.cls.has('anim'), 'gone from the screen');
  unmountAll();
  assert.equal(seen.nodes.size, 0, 'a message taken down is not watched');
});

test('with motion off it stands still, seen or not, and the switch is followed', () => {
  const v = shown({ still: true });
  assert.ok(v.node.cls.has('still') && !v.node.cls.has('anim'));
  io.at(-1).say(v.node, true);
  assert.ok(v.node.cls.has('still') && !v.node.cls.has('anim'));
  v.set({ still: false });
  assert.ok(v.node.cls.has('anim'));
  unmountAll();
});

test('a text that is known to be seen moves at once and is not watched', () => {
  const before = io.length;
  const v = shown({ watch: false });
  assert.ok(v.node.cls.has('anim'));
  assert.equal(io.length, before);
  unmountAll();
});

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the running comment is drawn with the motion switch of the view', () => {
  const overlay = src('components/call/StageOverlay.svelte');
  assert.match(overlay, /\$: still = overlayStill\(reducedMotionPreferred\(\), \$reduceMotionPref\);/);
  assert.match(overlay, /new ToneText\(\{ target: el, props: \{ tone: e\.tone, text: e\.text, video: true, still, watch: false \} \}\)/);
});

test('the samples in the tone menu follow the app\'s switch and the system', () => {
  const composer = src('features/chat/Composer.svelte');
  assert.match(composer, /\$: tonesStill = \$reduced \|\| motionReduced\(reducedMotionPreferred\(\), \$reduceMotionPref\);/);
  assert.match(composer, /<ToneText tone=\{it\.tone\}[^>]*still=\{tonesStill\}/);
});

test('the glyph of a tone stands in the icon column of the menu, under the icon of ordinary text', () => {
  const menu = src('components/ui/Menu.svelte');
  assert.match(menu, /<span class="ic">\{#if it\.glyph\}\{@html it\.glyph\}\{:else if it\.icon\}<Icon name=\{it\.icon\} size=\{16\} \/>\{\/if\}<\/span>/);
  assert.match(menu, /\.ic :global\(svg\) \{ width: 16px; height: 16px; \}/);
  const composer = src('features/chat/Composer.svelte');
  assert.match(composer, /tone: name, glyph: toneGlyph\(name\),/);
  assert.doesNotMatch(composer, /tm-glyph/, 'no second glyph beside an empty column');
});

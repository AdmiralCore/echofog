import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// LOOK-7b: the wiring of the 3D layer that the unit tests of the pieces do not reach. The layer is read as text: it needs a WebGL
// context to run. Each check names the rule it holds.
const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8').split('\r\n').join('\n');
const layer = src('lib/components/ThemeLayers.svelte');
const preview = src('lib/features/look/ScenePreview.svelte');

test('the loop runs only when the layer has a context, the stop rules allow it and the motion switch is on', () => {
  assert.match(layer, /\$:\s*running\s*=\s*!!gl\s*&&\s*play\s*&&\s*\$zones\.anim;/);
  assert.match(layer, /\$:\s*sync\(running,\s*gl\);/);
  assert.match(layer, /function sync\(on\) \{\s*if \(stop\) \{ stop\(\); stop = null; \}\s*if \(!gl\) return;\s*if \(on\) stop = animate\(tick\);\s*else still\(\);/);
  assert.match(layer, /import \{ animate \} from '\.\/call\/backdrops\/loop\.js'/);
  assert.doesNotMatch(layer + preview, /requestAnimationFrame/);
});

test('a lost context stops the loop and keeps the browser able to restore it; a restored one rebuilds the scene; only for the canvas that is current', () => {
  assert.match(layer, /function lost\(e\) \{\s*if \(e\.target !== cv\) return;\s*e\.preventDefault\(\);[\s\S]*?stop\(\); stop = null; \}\s*gl = null;/);
  assert.match(layer, /function restored\(e\) \{ if \(e\.target === cv\) build\(scene, cv, true\); \}/);
  assert.match(layer, /addEventListener\('webglcontextlost', lost\)/);
  assert.match(layer, /addEventListener\('webglcontextrestored', restored\)/);
  assert.match(layer, /if \(!el\.__look\) \{/, 'listeners are put on a canvas once');
});

test('the time of a scene counts from the first frame of the layer, plus the start of the scene', () => {
  assert.match(layer, /const tick = \(t\) => \{ if \(began === null\) began = t; draw\(t - began\); \};/);
  assert.match(layer, /gl\.draw\(t \+ SH\[scene\]\.t0, rgb\)/);
  assert.match(preview, /if \(began === null\) began = t;[^}]*gl\.draw\(t - began \+ SH\[scene\]\.t0/);
  assert.match(layer, /const still = \(\) => draw\(0\);/);
});

test('the size of the canvas follows the layer: drawn at the scaled size, redrawn on a resize while the scene stands still', () => {
  assert.match(layer, /const s = canvasSize\(r\.width, r\.height, window\.devicePixelRatio\);[\s\S]{0,400}const el = cv;\s*if \(el\.width !== s\.w \|\| el\.height !== s\.h\) \{ el\.width = s\.w; el\.height = s\.h; \}/);
  assert.match(layer, /ro = new ResizeObserver\(\(\) => \{ measure\(\); redraw\(\); \}\);\s*ro\.observe\(layer\);/);
  assert.match(layer, /if \(ro\) ro\.disconnect\(\)/);
});

test('a new scene gets a new canvas ({#key}), and the canvas of the scene before is not built on: its context is gone (no "shader sea: null")', () => {
  assert.match(layer, /\{#key scene\}<canvas class="bg-scene" bind:this=\{cv\} data-scene=\{scene\}><\/canvas>\{\/key\}/);
  assert.match(preview, /\{#key scene\}<canvas bind:this=\{cv\} data-scene=\{scene\}/);
  for (const s of [layer, preview]) {
    const b = s.match(/function (?:build|make)\(id, el(?:, again)?\) \{([\s\S]*?)\n  \}/)[1];
    const rel = b.indexOf('release()');
    const guard = b.indexOf('el.dataset.scene !== id');
    const make = b.indexOf('glMake(');
    assert.ok(rel >= 0 && guard > rel && make > guard, 'the old context is released, then the stale canvas is skipped, then the shader is built');
  }
});

test('the empty screen "Choose a chat" is made see-through by its own rule, as strong as the scoped one', () => {
  const css = src('lookbg.css');
  assert.match(css, /html\[data-userbg\] \.chats > section\[class\] \{ background: color-mix\(/);
  assert.match(css, /html\[data-userbg\] \.chats aside\[class\]/);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createScene, watchDpr } from '../src/lib/scenelife.js';
import { canvasSize } from '../src/lib/glscene.js';
import { rd } from './colorlab.mjs';

// LOOK-RESIZE-1: the 3D background of a window follows the size of the window and the scale of the screen, comes back after the
// WebGL context is taken away, and one canvas keeps one context.
function rig({ w = 1280, h = 800, dpr = 1, makeFails = false } = {}) {
  const on = new Map();
  const canvas = { width: 300, height: 150, addEventListener: (k, f) => on.set(k, f), removeEventListener: (k, f) => { if (on.get(k) === f) on.delete(k); } };
  const r = { canvas, on, size: { w, h }, dpr, made: 0, killed: 0, draws: [], lost: 0, restored: 0, remounts: 0, timers: new Map(), n: 0, fail: makeFails };
  r.scene = createScene({
    canvas,
    make: () => { if (r.fail) return null; r.made++; return { draw: (t, rgb) => r.draws.push([canvas.width, canvas.height]), kill: () => r.killed++ }; },
    measure: () => r.size,
    dpr: () => r.dpr,
    onLost: () => r.lost++,
    onRestored: () => r.restored++,
    onStuck: () => r.remounts++,
    timers: { set: (f) => { r.timers.set(++r.n, f); return r.n; }, clear: (id) => r.timers.delete(id) },
  });
  r.fire = (k) => { const e = { target: canvas, prevented: false, preventDefault() { this.prevented = true; } }; const f = on.get(k); if (f) f(e); return e; };
  r.run = () => { for (const [id, f] of [...r.timers]) { r.timers.delete(id); f(); } };
  return r;
}

test('the size of the canvas follows the window and the scale of the screen (capped at 1.5)', () => {
  assert.deepEqual(canvasSize(1280, 800), { w: 768, h: 480 });
  assert.deepEqual(canvasSize(1280, 800, 1.5), { w: 1152, h: 720 });
  assert.deepEqual(canvasSize(1280, 800, 3), { w: 1152, h: 720 }, 'capped');
  assert.deepEqual(canvasSize(1280, 800, 0), { w: 768, h: 480 }, 'junk is 1');
  assert.deepEqual(canvasSize(200, 100, 1.25), { w: 250, h: 125 });
});

test('enlarging and shrinking the window: every step draws a frame at the new size, with one context after 20 steps', () => {
  const r = rig();
  const sizes = [[1280, 800], [1920, 1080], [1280, 800]];
  for (let i = 0; i < 20; i++) {
    const [w, h] = sizes[i % 3];
    r.size = { w, h };
    r.scene.resize(1, [1, 2, 3]);
    const want = canvasSize(w, h);
    assert.deepEqual([r.canvas.width, r.canvas.height], [want.w, want.h], 'step ' + i);
    assert.deepEqual(r.draws.at(-1), [want.w, want.h], 'a frame at once, also when the loop does not run');
  }
  assert.equal(r.made, 1);
  assert.equal(r.killed, 0);
});

test('another screen with another scale: the canvas is resized and drawn', () => {
  const r = rig();
  r.scene.resize(1, [0, 0, 0]);
  r.dpr = 1.5;
  r.scene.resize(1, [0, 0, 0]);
  assert.deepEqual([r.canvas.width, r.canvas.height], [1152, 720]);
  assert.equal(r.made, 1);
});

test('the context taken away and given back: the loop is stopped, one new context, a frame', () => {
  const r = rig();
  const e = r.fire('webglcontextlost');
  assert.equal(e.prevented, true, 'otherwise the browser never gives it back');
  assert.equal(r.lost, 1);
  assert.equal(r.scene.alive(), false);
  r.size = { w: 1920, h: 1080 };
  r.scene.resize(1, [0, 0, 0]); // no context: nothing, no throw
  r.fire('webglcontextrestored');
  assert.equal(r.made, 2);
  assert.equal(r.restored, 1);
  assert.equal(r.scene.alive(), true);
  assert.equal(r.timers.size, 0, 'no remount after a restore');
});

test('the context is not given back (or cannot be made again): the owner is asked once for a new canvas', () => {
  const r = rig();
  r.fire('webglcontextlost');
  r.run();
  assert.equal(r.remounts, 1);
  const s = rig();
  s.fire('webglcontextlost');
  s.fail = true;
  s.fire('webglcontextrestored');
  s.run();
  assert.equal(s.remounts, 1);
});

test('release: the context is let go once, no listener and no timer stays', () => {
  const r = rig();
  r.fire('webglcontextlost');
  r.scene.release();
  assert.equal(r.on.size, 0);
  assert.equal(r.timers.size, 0);
  const s = rig();
  s.scene.release();
  s.scene.release();
  assert.equal(s.killed, 1);
});

test('watchDpr: a change of the scale of the screen is told, again and again, until stopped', () => {
  const queries = [];
  const win = { devicePixelRatio: 1, matchMedia: (q) => { const m = { q, l: null, addEventListener: (_, f) => { m.l = f; }, removeEventListener: () => { m.l = null; } }; queries.push(m); return m; } };
  let told = 0;
  const stop = watchDpr(win, () => told++);
  win.devicePixelRatio = 1.5; queries.at(-1).l();
  win.devicePixelRatio = 1; queries.at(-1).l();
  assert.equal(told, 2);
  assert.match(queries[1].q, /1\.5dppx/);
  stop();
  assert.ok(queries.every((m) => m.l === null));
  assert.doesNotThrow(() => watchDpr(undefined, () => {})());
});

test('ThemeLayers draws its scene through createScene, redraws on every resize and on a new scale, and takes a new canvas when stuck', () => {
  const src = rd('../src/lib/components/ThemeLayers.svelte');
  assert.match(src, /createScene\(\{/);
  assert.match(src, /new ResizeObserver\(\(\) => \{ measure\(\); redraw\(\); \}\)/);
  assert.match(src, /watchDpr\(window, redraw\)/);
  assert.match(src, /\{#key scene \+ ':' \+ remount\}/);
  assert.match(src, /onStuck: \(\) => \{ if \(remount < MAX_REMOUNT\) remount \+= 1; \}/);
  assert.doesNotMatch(src, /if \(gl && !running\) still\(\); \}\);/);
});

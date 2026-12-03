import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// LOOK-RESIZE-1: the 3D background of a window follows the size of the window and the scale of the screen, comes back after the
// WebGL context is taken away (also when the browser does not give it back), and keeps one context over many resizes. The
// component runs on the fake DOM of the harness with its own ResizeObserver, devicePixelRatio and context events.

installDom();
const clock = fakeClock();
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
document.addEventListener ||= () => {};
document.removeEventListener ||= () => {};

const size = { w: 1280, h: 800 };
const canvases = [];
const makeEl = document.createElement;
document.createElement = (tag) => {
  const el = makeEl(tag);
  el.getBoundingClientRect = () => ({ width: size.w, height: size.h });
  Object.defineProperty(el, 'clientWidth', { get: () => size.w });
  Object.defineProperty(el, 'clientHeight', { get: () => size.h });
  el.dataset = new Proxy({}, { get: (_t, k) => el.attrs['data-' + String(k)] });
  if (tag === 'canvas') { el.width = 300; el.height = 150; canvases.push(el); }
  return el;
};
const queries = [];
globalThis.window.devicePixelRatio = 1;
globalThis.window.matchMedia = (q) => { const m = { q, l: null, matches: false, addEventListener: (_, f) => { m.l = f; }, removeEventListener: () => { m.l = null; } }; queries.push(m); return m; };
const ros = [];
globalThis.ResizeObserver = class { constructor(cb) { this.cb = cb; this.live = true; ros.push(this); } observe() {} disconnect() { this.live = false; } };
globalThis.IntersectionObserver = class { observe() {} disconnect() {} };

const { writable } = await import('./svelte-store-stub.mjs');
const glscene = await import('../src/lib/glscene.js');
const rules = await import('../src/lib/effects/rules.js');
const gls = { made: [], killed: 0, draws: [], fail: false };
const loops = [];
const scenelife = await import('../src/lib/scenelife.js');
const stubs = {
  '../scenelife.js': scenelife,
  '../stores/zones.js': { zones: writable({ zones: { all: { type: 'scene', scene: 'sea' } }, anim: true }), bgVersion: writable(0), zoneStyle: () => ({ bg: '', dim: 0, blur: 0, scale: 1 }) },
  '../bgfiles.js': { getBg: async () => undefined, shouldPlay: () => true },
  '../stores/call.store.js': { isCallActive: writable(false) },
  '../shaders.js': { SH: { sea: { t0: 0 } }, glMake: (el) => { if (gls.fail) return null; gls.made.push(el); return { draw: () => gls.draws.push([el.width, el.height]), kill: () => { gls.killed++; } }; } },
  '../glscene.js': glscene,
  '../stores/accent.js': { accent: writable('#ffffff') },
  '../stores/theme.js': { theme: writable('dark') },
  '../stores/skin.js': { skin: writable('default') },
  '../stores/fx.js': { fxMode: writable('off'), fxHaltedStore: writable(false), callBusyStore: writable(false) },
  '../services/call.service.js': { callState: writable({}) },
  '../effects/rules.js': rules,
  './call/backdrops/loop.js': { animate: (fn) => { const l = { fn, alive: true }; loops.push(l); return () => { l.alive = false; }; } },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: ThemeLayers } = await import('../src/lib/components/ThemeLayers.svelte');
const { createStuckTimer, watchDpr } = scenelife;

const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); flush(); };
const resize = (w, h) => { size.w = w; size.h = h; ros.filter((r) => r.live).forEach((r) => r.cb()); flush(); };
const canvas = () => canvases.at(-1);
const sizeOf = (c) => [c.width, c.height];
const want = (w, h, d = 1) => { const s = glscene.canvasSize(w, h, d); return [s.w, s.h]; };
const fire = (c, k) => { const e = { target: c, prevented: false, preventDefault() { e.prevented = true; } }; (c.handlers[k] || []).slice().forEach((f) => f(e)); flush(); return e; };
afterEach(() => { unmountAll(); canvases.length = 0; ros.length = 0; loops.length = 0; queries.length = 0; gls.made.length = 0; gls.draws.length = 0; gls.killed = 0; gls.fail = false; size.w = 1280; size.h = 800; window.devicePixelRatio = 1; });

const up = async () => { const m = mount(ThemeLayers, { zone: 'all' }); await settle(); return m; };

test('the size of the canvas follows the scale of the screen (capped at 1.5)', () => {
  assert.deepEqual(glscene.canvasSize(1280, 800), { w: 768, h: 480 });
  assert.deepEqual(glscene.canvasSize(1280, 800, 1.5), { w: 1152, h: 720 });
  assert.deepEqual(glscene.canvasSize(1280, 800, 3), { w: 1152, h: 720 }, 'capped');
  assert.deepEqual(glscene.canvasSize(1280, 800, 0), { w: 768, h: 480 }, 'junk is 1');
  assert.deepEqual(glscene.canvasSize(200, 100, 1.25), { w: 250, h: 125 });
});

test('1280x800 -> 1920x1080 -> back: a frame at the new size at once, also when the loop is off; 20 resizes, one context', async () => {
  await up();
  assert.equal(gls.made.length, 1);
  loops.forEach((l) => { l.alive = false; }); // the loop switched the backdrop off (over its budget): nobody draws any more
  const steps = [[1920, 1080], [1280, 800]];
  for (let i = 0; i < 20; i++) {
    const [w, h] = steps[i % 2];
    gls.draws.length = 0;
    resize(w, h);
    assert.deepEqual(sizeOf(canvas()), want(w, h), 'step ' + i);
    assert.deepEqual(gls.draws.at(-1), want(w, h), 'drawn, step ' + i);
  }
  assert.equal(gls.made.length, 1);
  assert.equal(gls.killed, 0);
});

test('a screen with another scale: the canvas is resized and drawn; unmount stops watching', async () => {
  const m = await up();
  window.devicePixelRatio = 1.5;
  gls.draws.length = 0;
  queries.filter((q) => q.l).forEach((q) => q.l());
  flush();
  assert.deepEqual(sizeOf(canvas()), want(1280, 800, 1.5));
  assert.deepEqual(gls.draws.at(-1), want(1280, 800, 1.5));
  m.destroy();
  assert.ok(queries.every((q) => !q.l));
});

test('the context is taken away and given back: one new context on the same canvas', async () => {
  await up();
  const c = canvas();
  assert.equal(fire(c, 'webglcontextlost').prevented, true);
  fire(c, 'webglcontextrestored');
  clock.advance(10000);
  await settle();
  assert.equal(gls.made.length, 2);
  assert.equal(canvas(), c, 'no new canvas after a restore');
});

test('the context is not given back: a new canvas with a new context, at the new size; at most 3 times', async () => {
  await up();
  for (let i = 1; i <= 5; i++) {
    const before = canvas();
    fire(before, 'webglcontextlost');
    resize(1920, 1080);
    clock.advance(2000);
    await settle();
    if (i <= 3) {
      assert.notEqual(canvas(), before, 'new canvas ' + i);
      assert.equal(gls.made.length, 1 + i);
      assert.deepEqual(sizeOf(canvas()), want(1920, 1080));
    }
  }
  assert.equal(gls.made.length, 4, 'no endless recreation');
});

test('a restore that cannot make the context again is a stuck one too', async () => {
  await up();
  const c = canvas();
  fire(c, 'webglcontextlost');
  gls.fail = true;
  fire(c, 'webglcontextrestored');
  gls.fail = false;
  clock.advance(2000);
  await settle();
  assert.notEqual(canvas(), c);
});

test('unmount while waiting: no new canvas, no timer left to fire', async () => {
  const m = await up();
  fire(canvas(), 'webglcontextlost');
  m.destroy();
  const n = canvases.length;
  clock.advance(10000);
  await settle();
  assert.equal(canvases.length, n);
});

test('createStuckTimer and watchDpr on their own', () => {
  const t = new Map(); let id = 0; let stuck = 0;
  const s = createStuckTimer(() => stuck++, { wait: 5, set: (f) => { t.set(++id, f); return id; }, clear: (k) => t.delete(k) });
  s.arm(); s.arm();
  assert.equal(t.size, 1, 'armed once');
  s.disarm(); assert.equal(t.size, 0);
  s.arm(); [...t.values()][0](); assert.equal(stuck, 1);
  const q = []; const win = { devicePixelRatio: 1, matchMedia: (x) => { const m = { x, l: null, addEventListener: (_, f) => { m.l = f; }, removeEventListener: () => { m.l = null; } }; q.push(m); return m; } };
  let told = 0; const stop = watchDpr(win, () => told++);
  win.devicePixelRatio = 1.5; q.at(-1).l();
  win.devicePixelRatio = 1; q.at(-1).l();
  assert.equal(told, 2);
  assert.match(q[1].x, /1\.5dppx/);
  stop();
  assert.ok(q.every((m) => m.l === null));
  assert.doesNotThrow(() => watchDpr(undefined, () => {})());
});

test('the running loop draws after the window grew: the canvas takes the new size and keeps its context (it is not killed)', async () => {
  await up();
  assert.equal(gls.made.length, 1);
  size.w = 1920; size.h = 1080;
  loops.filter((l) => l.alive).at(-1).fn(5);
  flush();
  assert.deepEqual(sizeOf(canvas()), want(1920, 1080, 1));
  assert.equal(gls.killed, 0, 'the context of a canvas on screen is never let go because its size changed');
  assert.equal(gls.made.length, 1);
});

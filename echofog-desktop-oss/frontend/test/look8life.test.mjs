import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// The life of the layers component on a fake DOM (LOOK-8 acceptance): it starts one frame loop when it has something to draw,
// builds its systems anew (never adds), stops on every reason to stand and on unmount. Plus the real store of the effects
// with a fake document: the window hiding stops the effects, and the css that stops them in the other modes.

installDom();
fakeClock();
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

// ---- the fake DOM gets what the component reads: a size, a context, the observers --------------------------------------
const ctx = new Proxy({}, { get: (_t, k) => (k === 'createLinearGradient' ? () => ({ addColorStop() {} }) : () => {}), set: () => true });
document.addEventListener ||= () => {};
document.removeEventListener ||= () => {};
const made = [];
const makeEl = document.createElement;
document.createElement = (tag) => {
  const el = makeEl(tag);
  el.clientWidth = 400;
  el.clientHeight = 300;
  el.getContext = () => ctx;
  made.push(el);
  return el;
};
globalThis.window.innerWidth = 1200;
globalThis.window.innerHeight = 800;
const observers = { io: [], ro: [] };
globalThis.IntersectionObserver = class { constructor(cb) { this.cb = cb; this.live = true; observers.io.push(this); } observe() {} disconnect() { this.live = false; } };
globalThis.ResizeObserver = class { constructor(cb) { this.cb = cb; this.live = true; observers.ro.push(this); } observe() {} disconnect() { this.live = false; } };

const { writable } = await import('./svelte-store-stub.mjs');
const rules = await import('../src/lib/effects/rules.js');
const particles = await import('../src/lib/effects/particles.js');
const color = await import('../src/lib/color.js');

const skin = writable('inferno');
const fxMode = writable('on');
const fxHaltedStore = writable(false);
const callBusyStore = writable(false);
const callState = writable({});
const loops = []; // every frame loop the component started: { fn, alive }
const built = []; // every system built, in order
let stepped = 0;
const stubs = {
  // the user's own background (LOOK-5..7) lives in the same component: nothing chosen here
  '../stores/zones.js': { zones: writable({ zones: {}, anim: true }), bgVersion: writable(0), zoneStyle: () => null },
  '../bgfiles.js': { getBg: async () => undefined, shouldPlay: () => true },
  '../stores/call.store.js': { isCallActive: writable(false) },
  '../shaders.js': { glMake: () => null, SH: {} },
  '../glscene.js': { canvasSize: () => ({ w: 2, h: 2 }), parseRgb: () => [128, 128, 128] },
  '../stores/accent.js': { accent: writable('#ffffff') },
  '../stores/theme.js': { theme: writable('dark') },
  '../stores/skin.js': { skin },
  '../stores/fx.js': { fxMode, fxHaltedStore, callBusyStore },
  '../services/call.service.js': { callState },
  '../effects/rules.js': rules,
  '../effects/particles.js': {
    systemsFor: particles.systemsFor,
    buildSystem: (s, box, win) => { const b = particles.buildSystem(s, box, win); built.push(b); return b; },
    stepSystem: () => { stepped++; },
  },
  '../color.js': color,
  './call/backdrops/loop.js': { animate: (fn) => { const l = { fn, alive: true }; loops.push(l); return () => { l.alive = false; }; } },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: ThemeLayers } = await import('../src/lib/components/ThemeLayers.svelte');

const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); flush(); };
const alive = () => loops.filter((l) => l.alive).length;
const frame = () => { stepped = 0; for (const l of loops.filter((x) => x.alive)) l.fn(); return stepped; };
const reset = () => { made.length = 0; loops.length = 0; built.length = 0; observers.io.length = 0; observers.ro.length = 0; skin.set('inferno'); fxMode.set('on'); fxHaltedStore.set(false); callBusyStore.set(false); };
afterEach(() => { unmountAll(); reset(); });

test('life: mount starts one loop, a change of theme rebuilds the systems (never adds), unmount stops it: 0 -> 1 -> 0', async () => {
  assert.equal(alive(), 0);
  const m = mount(ThemeLayers, { zone: 'list' });
  await settle();
  assert.equal(alive(), 1, 'one loop after mount');
  assert.equal(frame(), 1, 'Inferno: one system in the list');
  skin.set('winter');
  await settle();
  assert.equal(alive(), 1, 'a change of theme does not start a second loop');
  assert.equal(frame(), 2, 'Snow: two systems in the list, not three');
  skin.set('inferno');
  await settle();
  assert.equal(frame(), 1, 'back to one: the systems are replaced, not piled up');
  m.destroy();
  assert.equal(alive(), 0, 'no loop after unmount');
  assert.ok(observers.io.every((o) => !o.live) && observers.ro.every((o) => !o.live), 'the observers are let go');
});

test('a theme without particles draws nothing: no loop, no system', async () => {
  skin.set('default');
  mount(ThemeLayers, { zone: 'list' });
  await settle();
  assert.equal(alive(), 0);
  assert.equal(built.length, 0);
  skin.set('lamp');
  await settle();
  assert.equal(alive(), 0);
});

test('only the mode "on" builds and draws: still and off build nothing and stop the loop', async () => {
  mount(ThemeLayers, { zone: 'list' });
  await settle();
  assert.equal(alive(), 1);
  const before = built.length;
  fxMode.set('still');
  await settle();
  assert.equal(alive(), 0, 'still: no loop');
  fxMode.set('off');
  await settle();
  assert.equal(alive(), 0, 'off: no loop');
  skin.set('winter');
  await settle();
  assert.equal(built.length, before, 'nothing is built while the mode is not "on"');
  fxMode.set('on');
  await settle();
  assert.equal(alive(), 1, 'on again: one loop');
});

test('the effects stand when halted (window hidden, a call with a picture) and go on when it ends', async () => {
  mount(ThemeLayers, { zone: 'rail' });
  await settle();
  assert.equal(alive(), 1);
  fxHaltedStore.set(true);
  await settle();
  assert.equal(alive(), 0);
  fxHaltedStore.set(false);
  await settle();
  assert.equal(alive(), 1);
  assert.equal(loops.length, 2, 'a new loop, the old one was let go');
});

test('a layer that is not on screen stands, and goes on when it is seen again', async () => {
  mount(ThemeLayers, { zone: 'rail' });
  await settle();
  assert.equal(observers.io.length, 1);
  observers.io[0].cb([{ isIntersecting: false }]);
  await settle();
  assert.equal(alive(), 0, 'not seen: stands');
  observers.io[0].cb([{ isIntersecting: true }]);
  await settle();
  assert.equal(alive(), 1, 'seen: goes on');
});

test('LOOK-8b: a batch of entries counts by its last one (seen then gone = stands; gone then seen = goes on)', async () => {
  mount(ThemeLayers, { zone: 'rail' });
  await settle();
  observers.io[0].cb([{ isIntersecting: true }, { isIntersecting: false }]);
  await settle();
  assert.equal(alive(), 0, 'the last entry says gone: stands');
  observers.io[0].cb([{ isIntersecting: false }, { isIntersecting: true }]);
  await settle();
  assert.equal(alive(), 1, 'the last entry says seen: goes on');
});

test('LOOK-8b: a resize of the layer measures it again and builds the systems for the new size', async () => {
  mount(ThemeLayers, { zone: 'rail' });
  await settle();
  const before = built.length;
  const host = made.find((e) => /look-layers/.test((e.getAttribute && e.getAttribute('class')) || e.className || ''));
  assert.ok(host, 'the layer');
  host.clientWidth = 200;
  host.clientHeight = 150;
  observers.ro.forEach((o) => o.cb());
  await settle();
  assert.ok(built.length > before, 'rebuilt');
  assert.equal(built[built.length - 1].box.w, 200);
  assert.equal(built[built.length - 1].box.h, 150);
  assert.equal(alive(), 1, 'still one loop');
});

test('LOOK-8b: a zone draws the systems of all (not only the ones that name it); the layer of the whole window draws none', async () => {
  skin.set('winter');
  mount(ThemeLayers, { zone: 'rail' });
  await settle();
  assert.equal(frame(), 1, 'rail of winter: the snow of all');
  mount(ThemeLayers, { zone: 'all' });
  await settle();
  assert.equal(alive(), 1, 'the layer of the whole window starts no loop of effects');
});

test('the call state with a picture is told to the store, a voice call is not', async () => {
  mount(ThemeLayers, { zone: 'rail' });
  await settle();
  callState.set({ inCall: true, isCameraOn: false });
  await settle();
  let busy; callBusyStore.subscribe((v) => { busy = v; })();
  assert.equal(busy, false);
  callState.set({ inCall: true, isScreenSharing: true });
  await settle();
  callBusyStore.subscribe((v) => { busy = v; })();
  assert.equal(busy, true);
});

// ---- the real store with a fake document ---------------------------------------------------------------------------
test('store: the window hiding (visibilitychange) halts the effects, showing it lets them go', async () => {
  const handlers = {};
  const root = { dataset: {} };
  globalThis.document = { hidden: false, addEventListener: (ev, fn) => { handlers[ev] = fn; }, documentElement: root };
  const fx = await import('../src/lib/stores/fx.js?life');
  const { get } = await import('./svelte-store-stub.mjs');
  assert.equal(typeof handlers.visibilitychange, 'function', 'the store listens to visibilitychange');
  assert.equal(get(fx.fxHaltedStore), false);
  globalThis.document.hidden = true;
  handlers.visibilitychange();
  assert.equal(get(fx.windowHidden), true);
  assert.equal(get(fx.fxHaltedStore), true);
  globalThis.document.hidden = false;
  handlers.visibilitychange();
  assert.equal(get(fx.fxHaltedStore), false);
  assert.equal(root.dataset.fx, 'on');
});

// ---- the css that stops the effects in the other modes ----------------------------------------------------------------
test('css: each part of the layer is named in the rules for still and for halted', () => {
  const css = readFileSync(new URL('../src/effects.css', import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
  const parts = ['.look-layers', '.look-layers::before', '.look-layers::after', '.look-layers *', '.look-layers *::before', '.look-layers *::after', '.look-front', '.look-front *'];
  for (const [attr, decl] of [['[data-fx="still"]', 'animation: none'], ['[data-fx-halt]', 'animation-play-state: paused']]) {
    const rule = css.split('}').map((r) => r.trim()).find((r) => r.includes(attr) && r.includes(decl));
    assert.ok(rule, `${attr} rule`);
    const sels = rule.split('{')[0].split(',').map((s) => s.trim());
    for (const p of parts) assert.ok(sels.includes(`:root${attr} ${p}`), `${attr} ${p}`);
  }
  const off = css.split('}').map((r) => r.trim()).find((r) => r.includes('[data-fx="off"]'));
  assert.ok(off.includes(':root[data-fx="off"] .look-layers') && off.includes(':root[data-fx="off"] .look-front') && /display:\s*none/.test(off));
});

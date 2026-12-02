import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import enNs from '../src/lib/i18n/ns/lookfx.js';

const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const rules = await import('../src/lib/effects/rules.js');
const P = await import('../src/lib/effects/particles.js');
const { SKINS } = await import('../src/lib/skins.js');

// ---- the rules: mode, call, halt ----------------------------------------------------------------------------
test('mode: the switch off or reduced motion = no layers, moderate = layers stand, full = alive', () => {
  assert.equal(rules.fxMode(true, 'full'), 'on');
  assert.equal(rules.fxMode(true, 'moderate'), 'still');
  assert.equal(rules.fxMode(true, 'off'), 'off');
  for (const l of ['full', 'moderate', 'off']) assert.equal(rules.fxMode(false, l), 'off');
});

test('a call counts as busy only with a picture: camera, shared screen or a watched stream', () => {
  assert.equal(rules.callBusy({ inCall: false, isCameraOn: true }), false);
  assert.equal(rules.callBusy({ inCall: true, connecting: false }), false);
  assert.equal(rules.callBusy({ inCall: true, isCameraOn: true }), true);
  assert.equal(rules.callBusy({ inCall: true, isScreenSharing: true }), true);
  assert.equal(rules.callBusy({ inCall: true, watching: ['s1'] }), true);
  assert.equal(rules.callBusy({ inCall: true, watching: [], isCameraOn: false, isScreenSharing: false }), false);
  assert.equal(rules.callBusy(null), false);
});

test('halt: hidden window, a call with a picture, or a mode with nothing to move', () => {
  assert.equal(rules.fxHalted({ hidden: false, call: false, mode: 'on' }), false);
  assert.equal(rules.fxHalted({ hidden: true, call: false, mode: 'on' }), true);
  assert.equal(rules.fxHalted({ hidden: false, call: true, mode: 'on' }), true);
  assert.equal(rules.fxHalted({ hidden: false, call: false, mode: 'still' }), true);
  assert.equal(rules.fxHalted({ hidden: false, call: false, mode: 'off' }), true);
});

test('the stored switch: only "off" turns it off, a damaged value is the default (on)', () => {
  assert.equal(rules.validFx('off'), false);
  for (const v of ['on', null, undefined, '', 'maybe', 0, {}, '1']) assert.equal(rules.validFx(v), true);
  assert.equal(rules.FX_KEY, 'echofog.fx');
});

// ---- the store ----------------------------------------------------------------------------------------------
test('store: a damaged value in localStorage gives the default, set() saves and checks', async () => {
  storage.set('echofog.fx', '\u0000{garbage');
  const m = await import('../src/lib/stores/fx.js?damaged');
  const { get } = await import('svelte/store');
  assert.equal(get(m.fxSwitch), true);
  m.fxSwitch.set(false);
  assert.equal(storage.get('echofog.fx'), 'off');
  m.fxSwitch.set(true);
  assert.equal(storage.has('echofog.fx'), false); // the default is not stored
  m.fxSwitch.set('nonsense');
  assert.equal(get(m.fxSwitch), true);
  storage.set('echofog.fx', 'off');
  const m2 = await import('../src/lib/stores/fx.js?stored');
  assert.equal(get(m2.fxSwitch), false);
  storage.delete('echofog.fx');
});

test('store: the mode follows the switch and the motion mode; the halt follows window and call', async () => {
  const { get } = await import('svelte/store');
  const m = await import('../src/lib/stores/fx.js?mode');
  const { animationMode } = await import('../src/lib/motion.js');
  m.fxSwitch.set(true);
  animationMode.set('full');
  assert.equal(get(m.fxMode), 'on');
  animationMode.set('moderate');
  assert.equal(get(m.fxMode), 'still');
  animationMode.set('off');
  assert.equal(get(m.fxMode), 'off');
  animationMode.set('full');
  m.fxSwitch.set(false);
  assert.equal(get(m.fxMode), 'off');
  m.fxSwitch.set(true);
  assert.equal(get(m.fxHaltedStore), false);
  m.callBusyStore.set(true);
  assert.equal(get(m.fxHaltedStore), true);
  m.callBusyStore.set(false);
  m.windowHidden.set(true);
  assert.equal(get(m.fxHaltedStore), true);
  m.windowHidden.set(false);
  assert.equal(get(m.fxHaltedStore), false);
});

// ---- particles ----------------------------------------------------------------------------------------------
const KIND_NAMES = ['ember', 'spark', 'dust', 'star', 'comet', 'bubble', 'petal', 'snow', 'firefly', 'pollen', 'rain', 'drop', 'wind', 'pix', 'glint', 'code'];

test('16 kinds of particles, each with a maker and a drawer', () => {
  assert.deepEqual([...P.PARTICLE_KINDS].sort(), [...KIND_NAMES].sort());
  for (const k of KIND_NAMES) {
    assert.equal(typeof P.KINDS[k]?.mk, 'function', k);
    assert.equal(typeof P.KINDS[k]?.dr, 'function', k);
  }
});

test('the table: only known themes, kinds and zones; the plain themes have no particles', () => {
  const ids = new Set(SKINS.map((s) => s.id));
  const keys = Object.keys(P.FX_TABLE);
  assert.ok(keys.length >= 15, 'the table of the sample has 19 themes');
  for (const id of keys) {
    assert.ok(ids.has(id), id);
    for (const [kind, zones, n, front] of P.FX_TABLE[id]) {
      assert.ok(KIND_NAMES.includes(kind), `${id}: ${kind}`);
      assert.ok(zones === 'all' || (Array.isArray(zones) && zones.length && zones.every((z) => P.ZONES.includes(z))), `${id} zones`);
      assert.ok(Number.isInteger(n) && n >= 0 && n <= 300, `${id} count`);
      assert.ok(front === 0 || front === 1, `${id} front`);
    }
  }
  for (const id of ['lamp', 'graphite', 'midnight', 'light', 'fog']) {
    for (const z of P.ZONES) assert.deepEqual(P.systemsFor(id, z), [], id);
  }
  assert.deepEqual(P.systemsFor('default', 'chat'), []);
  assert.deepEqual(P.systemsFor('not-a-theme', 'chat'), []);
});

test('systemsFor: a system is drawn only in its own zones; "all" only in the layer of the whole window (LOOK-11)', () => {
  assert.ok(P.systemsFor('inferno', 'rail').length > 0);
  assert.ok(P.systemsFor('inferno', 'list').length > 0);
  assert.equal(P.systemsFor('inferno', 'chat').length, 0);
  assert.ok(P.systemsFor('cosmos', 'all').some((s) => s.kind === 'star'));
  for (const z of P.ZONES) assert.ok(!P.systemsFor('cosmos', z).some((s) => s.kind === 'star'), z);
  assert.ok(P.systemsFor('cosmos', 'chat').some((s) => s.kind === 'comet'));
  assert.ok(!P.systemsFor('cosmos', 'rail').some((s) => s.kind === 'comet'));
});

test('countFor: shared by area, never above the cap, at least one for a listed zone', () => {
  const win = { w: 1200, h: 800 };
  const sys = { kind: 'snow', zones: 'all', n: 150, front: 0, opts: {} };
  const rail = P.countFor(sys, { x: 0, y: 0, w: 72, h: 800 }, win);
  const chat = P.countFor(sys, { x: 400, y: 0, w: 800, h: 800 }, win);
  assert.ok(rail >= 1 && rail < chat && chat <= 150);
  const whole = P.countFor(sys, { x: 0, y: 0, w: 1200, h: 800 }, win);
  assert.ok(whole <= 150 && whole >= 140);
  const area = P.countFor({ kind: 'star', zones: 'all', n: 0, front: 0, opts: {} }, { x: 0, y: 0, w: 4000, h: 3000 }, { w: 4000, h: 3000 });
  assert.ok(area > 0 && area <= 280);
  assert.equal(P.countFor({ kind: 'dust', zones: ['chat'], n: 26, front: 1, opts: {} }, { x: 0, y: 0, w: 0, h: 0 }, win), 0, 'an empty zone holds none');
});

function fakeCtx(log) {
  return new Proxy({}, {
    get: (_, k) => (k === 'createLinearGradient' ? () => ({ addColorStop() {} }) : typeof k === 'string' && /^[a-z]/.test(k) && !['shadowBlur', 'fillStyle', 'strokeStyle', 'lineWidth', 'lineCap', 'font', 'textAlign', 'shadowColor'].includes(k) ? (...a) => { log.push(k); } : undefined),
    set: () => true,
  });
}

test('every kind: builds, steps 120 frames without throwing, keeps its count, draws something', () => {
  const win = { w: 1000, h: 700 };
  const box = { x: 0, y: 0, w: 600, h: 700 };
  for (const kind of KIND_NAMES) {
    const sys = { kind, zones: 'all', n: 0, front: 0, opts: {} };
    const s = P.buildSystem({ ...sys, n: kind === 'comet' ? 1 : 30 }, box, win);
    assert.ok(s.P.length >= 1, kind);
    const before = s.P.length;
    const log = [];
    const ctx = fakeCtx(log);
    for (let i = 0; i < 120; i++) P.stepSystem(ctx, s, '255,140,60');
    assert.equal(s.P.length, before, kind);
    if (kind !== 'comet' && kind !== 'drop') assert.ok(log.length > 0, `${kind} drew`);
  }
});

test('a particle that left is born again: the count stays through a long run of a falling kind', () => {
  const s = P.buildSystem({ kind: 'rain', zones: 'all', n: 40, front: 0, opts: {} }, { x: 0, y: 0, w: 300, h: 300 }, { w: 300, h: 300 });
  const ctx = fakeCtx([]);
  const n0 = s.P.length;
  assert.ok(n0 > 0);
  for (let i = 0; i < 600; i++) P.stepSystem(ctx, s, '255,255,255');
  assert.equal(s.P.length, n0);
  assert.ok(s.P.every((p) => Number.isFinite(p.x) && Number.isFinite(p.y)));
});

// ---- css: no animation of effects outside "full" ------------------------------------------------------------
function rulesOf(css) {
  const flat = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const out = [];
  const re = /([^{}]+)\{([^{}]*)\}/g;
  let m;
  while ((m = re.exec(flat))) out.push({ sel: m[1].trim(), body: m[2] });
  return out;
}
const moving = (body) => body.split(';').some((d) => {
  const m = /^\s*(animation(?:-name)?|transition)\s*:\s*(.+?)\s*$/is.exec(d);
  return !!m && !/^(none|paused|0s|initial)\b/i.test(m[2].replace(/\s*!important\s*$/i, ''));
});

test('css: a rule that animates in effects.css or skins.css sits under data-fx="on" (so never in reduced motion)', () => {
  for (const f of ['../src/effects.css', '../src/skins.css']) {
    for (const r of rulesOf(src(f))) {
      if (!moving(r.body)) continue;
      assert.match(r.sel, /\[data-fx="on"\]/, `${f}: ${r.sel.slice(0, 80)}`);
    }
  }
});

test('css: effects.css hides the layers when off, stops animation when still or halted', () => {
  const css = src('../src/effects.css').replace(/\/\*[\s\S]*?\*\//g, '');
  assert.match(css, /:root\[data-fx="off"\][^{]*\.look-layers[^{]*\{[^}]*display:\s*none/);
  assert.match(css, /:root\[data-fx="still"\][^{]*\.look-layers[^{]*\{[^}]*animation:\s*none/);
  assert.match(css, /:root\[data-fx-halt\][^{]*\.look-layers[^{]*\{[^}]*animation-play-state:\s*paused/);
  assert.doesNotMatch(css, /backdrop-filter/, 'no blur in the effects layer rules');
});

test('css: no rule of the app aimed at data-motion="reduced" starts an animation of the effects', () => {
  for (const r of rulesOf(src('../src/effects.css'))) {
    if (/data-motion="reduced"/.test(r.sel)) assert.ok(!moving(r.body), r.sel);
  }
});

// ---- the component and the toggle ---------------------------------------------------------------------------
test('layers component: the shared frame loop, no frame loop of its own, a visibility observer, the stop rules', () => {
  const c = src('../src/lib/components/ThemeLayers.svelte');
  assert.match(c, /backdrops\/loop\.js/);
  assert.match(c, /animate\(/);
  assert.match(c, /IntersectionObserver/);
  assert.match(c, /fxHaltedStore|fxHalted/);
  assert.match(c, /effects\.css/);
  assert.doesNotMatch(c, /requestAnimationFrame/);
  for (const f of readdirSync(new URL('../src/lib/effects/', import.meta.url))) {
    assert.doesNotMatch(src('../src/lib/effects/' + f), /requestAnimationFrame/, f);
  }
});

test('the switch component: a Toggle bound to the store, texts by keys', () => {
  const c = src('../src/lib/components/FxToggle.svelte');
  assert.match(c, /Toggle/);
  assert.match(c, /fxSwitch/);
  assert.match(c, /look\.fx\.title/);
});

test('the layers keep the default look: no systems for the plain themes means no canvas', () => {
  const c = src('../src/lib/components/ThemeLayers.svelte');
  assert.match(c, /systemsFor/);
  assert.match(c, /\{#if/);
});

test('texts: ru and en of the switch side by side', () => {
  for (const lang of ['ru', 'en']) {
    for (const k of ['look.fx.title', 'look.fx.hint']) assert.ok(enNs[lang]?.[k], `${lang} ${k}`);
  }
  assert.deepEqual(Object.keys(enNs.ru).sort(), Object.keys(enNs.en).sort());
});

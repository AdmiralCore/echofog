import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import look from '../src/lib/i18n/ns/look.js';

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
const S = await import('../src/lib/shaders.js');
const G = await import('../src/lib/glscene.js');
const Z = await import('../src/lib/stores/zones.js');

const IDS = ['sea', 'synth', 'tunnel', 'metal', 'clouds', 'galaxy', 'aurora', 'warp', 'dots'];

test('nine 3D scenes, each one fragment shader, in the order of the gallery', () => {
  assert.deepEqual(Object.keys(S.SH), IDS);
  assert.deepEqual(S.SCENES.map((s) => s.id), IDS);
  for (const id of IDS) {
    assert.match(S.SH[id].f, /void main\(\)/, id);
    assert.equal(typeof S.SH[id].t0, 'number', id);
  }
  assert.match(S.GLH, /uniform vec2 R/);
  assert.equal(typeof S.glMake, 'function');
});

test('a big window draws at 0.6 of its size, a small one at full size, never under 2 px', () => {
  assert.equal(G.BIG_AREA, 300000);
  assert.equal(G.BIG_SCALE, 0.6);
  assert.deepEqual(G.canvasSize(400, 300), { w: 400, h: 300 });
  assert.deepEqual(G.canvasSize(1000, 700), { w: 600, h: 420 });
  assert.deepEqual(G.canvasSize(1, 1), { w: 2, h: 2 });
  assert.deepEqual(G.canvasSize(0, 0), { w: 2, h: 2 });
});

test('the accent colour of the page is read from what the browser reports', () => {
  assert.deepEqual(G.parseRgb('rgb(255, 0, 10)'), [255, 0, 10]);
  assert.deepEqual(G.parseRgb('rgba(1, 2, 3, 0.5)'), [1, 2, 3]);
  assert.deepEqual(G.parseRgb('color(srgb 1 0.5 0)'), [255, 128, 0]);
  assert.deepEqual(G.parseRgb(''), [128, 128, 128]);
  assert.deepEqual(G.parseRgb('red'), [128, 128, 128]);
});

test('a window may carry a scene: only a known one, the motion switch is on by default, the whole-window scene makes the panels see-through', () => {
  const v = Z.validZones({ zones: { all: { type: 'scene', scene: 'aurora' }, chat: { type: 'scene', scene: 'nope' }, rail: { type: 'scene' }, list: { type: 'color', scene: 'sea' } }, anim: false });
  assert.deepEqual([v.zones.all.type, v.zones.all.scene], ['scene', 'aurora']);
  assert.deepEqual([v.zones.chat.type, v.zones.chat.scene], ['theme', '']);
  assert.deepEqual([v.zones.rail.type, v.zones.rail.scene], ['theme', '']);
  assert.equal(v.zones.list.scene, '', 'a scene is kept only with the type scene');
  assert.equal(v.anim, false);
  assert.equal(Z.validZones({ anim: 'no' }).anim, true);
  assert.equal(Z.zonesView(v).attrs['data-userbg'], '');
  assert.deepEqual(Z.zoneStyle(v.zones.all), { bg: '', dim: 0.25, blur: 0, scale: 1 });
  assert.equal(typeof Z.setZoneScene, 'function');
});

test('the layer draws a scene on a canvas by the shared loop, stops by the rules of the video, and survives a lost context', () => {
  const s = src('lib/components/ThemeLayers.svelte');
  assert.match(s, /<canvas\b/);
  assert.match(s, /from '\.\.\/call\/backdrops\/loop\.js'|backdrops\/loop\.js/);
  assert.match(s, /animate\(/);
  assert.match(s, /glMake/);
  assert.match(s, /shouldPlay/);
  assert.match(s, /webglcontextlost/);
  assert.match(s, /webglcontextrestored/);
  assert.match(s, /canvasSize/);
  assert.match(s, /\.kill\(\)/);
  for (const f of ['lib/components/ThemeLayers.svelte', 'lib/glscene.js', 'lib/features/look/ScenePreview.svelte', 'lib/features/look/WindowsTab.svelte']) {
    assert.doesNotMatch(src(f), /requestAnimationFrame/, f);
  }
});

test('the tab has a gallery of the nine scenes with a preview and the motion switch', () => {
  assert.ok(existsSync(new URL('../src/lib/features/look/ScenePreview.svelte', import.meta.url)));
  const t = src('lib/features/look/WindowsTab.svelte');
  assert.match(t, /SCENES/);
  assert.match(t, /<ScenePreview\b/);
  assert.match(t, /setZoneScene/);
  assert.match(t, /<Toggle[^>]*anim|anim/);
  assert.match(t, /role="radio"|role="radiogroup"/);
  const style = (t.match(/<style>([\s\S]*?)<\/style>/) || [, ''])[1];
  assert.doesNotMatch(style, /#[0-9a-fA-F]{3,8}\b|rgba?\(/);
});

test('the texts of the scenes and the switch have English and Russian', () => {
  for (const id of IDS) assert.ok(look.en[`look.scene.${id}`] && look.ru[`look.scene.${id}`], id);
  for (const k of ['look.scene.title', 'look.scene.anim', 'look.scene.none', 'look.scene.preview']) assert.ok(look.en[k] && look.ru[k], k);
  const used = new Set();
  for (const f of ['WindowsTab', 'ScenePreview']) for (const m of src(`lib/features/look/${f}.svelte`).matchAll(/\$t\('(look\.[\w.]+)'/g)) if (!m[1].endsWith('.')) used.add(m[1]);
  for (const k of used) assert.ok(look.en[k] && look.ru[k], k);
});

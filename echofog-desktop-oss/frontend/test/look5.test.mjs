import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import look from '../src/lib/i18n/ns/look.js';

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const { get } = await import('svelte/store');
const Z = await import('../src/lib/stores/zones.js');
const B = await import('../src/lib/bgfiles.js');

const ZD = { type: 'theme', color: '#1a1a2e', name: '', scene: '', dim: 25, blur: 0 };
const DEF = { zones: { all: ZD, rail: ZD, list: ZD, chat: ZD }, paneOp: 55, paneBlur: 14, float: false, winR: 14, anim: true };

test('the background of the windows by default: nothing of its own in four places, panels half see-through, windows not floating', () => {
  assert.equal(Z.ZONES_KEY, 'echofog.zones');
  assert.deepEqual(Z.ZONE_IDS, ['all', 'rail', 'list', 'chat']);
  assert.deepEqual(Z.ZONES_DEFAULT, DEF);
});

test('what is read back is checked field by field: type, hex colour, ranges; a wrong field is the default of that field', () => {
  assert.deepEqual(Z.validZones(undefined), DEF);
  assert.deepEqual(Z.validZones('x'), DEF);
  assert.deepEqual(Z.validZones([]), DEF);
  const v = Z.validZones({ zones: { all: { type: 'color', color: '#AABBCC', dim: 60, blur: 12, name: 'x' }, chat: { type: 'image', name: 'sky.jpg', dim: 0, blur: 30 } }, paneOp: 20, paneBlur: 30, float: true, winR: 26 });
  assert.deepEqual(v.zones.all, { type: 'color', color: '#aabbcc', name: '', scene: '', dim: 60, blur: 12 });
  assert.deepEqual(v.zones.chat, { type: 'image', color: '#1a1a2e', name: 'sky.jpg', scene: '', dim: 0, blur: 30 });
  assert.deepEqual(v.zones.rail, ZD);
  assert.deepEqual([v.paneOp, v.paneBlur, v.float, v.winR], [20, 30, true, 26]);
  const bad = Z.validZones({ zones: { all: { type: 'gif', color: 'red', dim: 99, blur: -1 }, bogus: { type: 'color' }, rail: { type: 'image', name: 7 } }, paneOp: 5, paneBlur: 99, float: 'yes', winR: 40 });
  assert.deepEqual(bad.zones.all, ZD);
  assert.equal(bad.zones.bogus, undefined);
  assert.deepEqual(bad.zones.rail, { ...ZD, type: 'image' });
  assert.deepEqual([bad.paneOp, bad.paneBlur, bad.float, bad.winR], [55, 14, false, 14]);
  assert.deepEqual(Z.validZones({ zones: { all: { type: 'color', dim: 1.5 } } }).zones.all.dim, 25, 'whole numbers only');
  assert.deepEqual(Z.validZones({ zones: { __proto__: { all: { type: 'color' } } } }).zones.all, ZD);
});

test('the store keeps only what is valid, and a choice equal to the default leaves no key', () => {
  Z.zones.set({ ...DEF, float: true, winR: 99 });
  assert.equal(get(Z.zones).winR, 14);
  assert.equal(JSON.parse(storage.get('echofog.zones')).float, true);
  Z.resetZones();
  assert.deepEqual(get(Z.zones), DEF);
  assert.equal(storage.has('echofog.zones'), false);
});

test('the page gets nothing for the default; an own background of the whole window and floating windows put their attributes', () => {
  assert.deepEqual(Z.zonesView(DEF), { attrs: {}, vars: {} });
  const own = { ...DEF, zones: { ...DEF.zones, all: { ...ZD, type: 'color' } }, paneOp: 30, paneBlur: 8, float: true, winR: 20 };
  const v = Z.zonesView(own);
  assert.equal(v.attrs['data-userbg'], '');
  assert.equal(v.attrs['data-look-float'], '');
  assert.equal(v.vars['--pane-op'], '30');
  assert.equal(v.vars['--pane-blur'], '8px');
  assert.equal(v.vars['--look-winr'], '20px');
  const one = Z.zonesView({ ...DEF, zones: { ...DEF.zones, chat: { ...ZD, type: 'image' } } });
  assert.deepEqual(one, { attrs: {}, vars: {} }, 'a window of its own does not make the panels see-through');
});

test('the layer of a window: the colour or the picture, the dimming, the blur and the scale that hides the blurred edge', () => {
  assert.deepEqual(Z.zoneStyle({ ...ZD, type: 'color', color: '#112233', dim: 40, blur: 12 }), { bg: '#112233', dim: 0.4, blur: 12, scale: 1.1 });
  assert.deepEqual(Z.zoneStyle({ ...ZD, type: 'image', dim: 0, blur: 0 }), { bg: '', dim: 0, blur: 0, scale: 1 });
  assert.equal(Z.zoneStyle(ZD), null, 'the theme draws its own');
});

test('a picture is made smaller to 2560 px on the long side before it is kept, never larger; a key per window', () => {
  assert.equal(B.MAX_SIDE, 2560);
  assert.deepEqual(B.fitSize(4000, 3000, 2560), { w: 2560, h: 1920 });
  assert.deepEqual(B.fitSize(3000, 4000, 2560), { w: 1920, h: 2560 });
  assert.deepEqual(B.fitSize(800, 600, 2560), { w: 800, h: 600 });
  assert.deepEqual(B.fitSize(5000, 1, 2560), { w: 2560, h: 1 });
  assert.equal(B.bgKey('chat'), 'bg-chat');
});

const css = src('lookbg.css');
const rules = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^}]*)\}/g)].map((m) => ({ sel: m[1].trim(), body: m[2] }));

test('the styles of the backgrounds apply only under an own background or floating windows, never blur the messages', () => {
  assert.ok(rules.length >= 8, `${rules.length}`);
  for (const r of rules) for (const one of r.sel.split(',')) assert.match(one.trim(), /data-userbg|data-look-float|data-ubg/, one);
  assert.doesNotMatch(css, /\.msg|\.mrow|\.bub/);
  assert.match(css, /--pane-op/);
  assert.match(css, /backdrop-filter:\s*blur\(var\(--pane-blur/);
  assert.match(src('main.js'), /import '\.\/skins\.css';\s*import '\.\/lookbg\.css';/);
});

test('the layers of the windows: one more place for the whole window, the picture comes from the window store, no file drop, no frame loop of its own', () => {
  assert.match(src('lib/views/Shell.svelte'), /<ThemeLayers zone="all" \/>/);
  const layers = src('lib/components/ThemeLayers.svelte');
  assert.match(layers, /zones/);
  assert.match(layers, /getBg/);
  assert.match(layers, /revokeObjectURL/);
  const tab = src('lib/features/look/WindowsTab.svelte');
  for (const c of ['Tabs', 'LookSlider', 'Toggle', 'Button']) assert.match(tab, new RegExp(`<${c}\\b`), c);
  assert.match(tab, /type="file"/);
  assert.match(tab, /accept="image\//);
  for (const f of ['lib/features/look/WindowsTab.svelte', 'lib/components/ThemeLayers.svelte', 'lib/bgfiles.js', 'lib/stores/zones.js']) {
    const s = src(f);
    assert.doesNotMatch(s, /requestAnimationFrame/, f);
    assert.doesNotMatch(s, /on:drop|ondrop|dragover|addEventListener\(['"]drop/, f);
  }
  const P = src('lib/stores/lookpanel.js');
  assert.match(P, /LOOK_TABS = \['themes', 'messages', 'windows'\]/);
  assert.match(src('lib/features/look/LookPanel.svelte'), /WindowsTab/);
  assert.ok(existsSync(new URL('../src/lib/features/look/WindowsTab.svelte', import.meta.url)));
  const style = (tab.match(/<style>([\s\S]*?)<\/style>/) || [, ''])[1];
  assert.doesNotMatch(style, /#[0-9a-fA-F]{3,8}\b|rgba?\(/, 'a colour of its own in the styles');
});

test('the texts of the tab have English and Russian', () => {
  const used = new Set();
  for (const m of src('lib/features/look/WindowsTab.svelte').matchAll(/\$t\('(look\.[\w.]+)'/g)) if (!m[1].endsWith('.')) used.add(m[1]);
  assert.ok(used.size >= 14, `${used.size}`);
  for (const k of used) assert.ok(look.en[k] && look.ru[k], k);
  for (const k of ['look.tab.windows', 'look.zone.all', 'look.zone.rail', 'look.zone.list', 'look.zone.chat', 'look.bg.theme', 'look.bg.color', 'look.bg.image']) assert.ok(look.en[k] && look.ru[k], k);
});

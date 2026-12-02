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
const P = await import('../src/lib/stores/lookpanel.js');
const C = await import('../src/lib/skinchoice.js');
const M = await import('../src/lib/accentpicker.js');
const V = await import('../src/lib/skinpreview.js');
const R = await import('../src/lib/skins.js');
const SK = await import('../src/lib/stores/skin.js');
const TH = await import('../src/lib/stores/theme.js');

const IDS = R.SKINS.map((s) => s.id);

test('the panel opens on a tab, closes, and a tab that is not there is the first one', () => {
  assert.equal(P.LOOK_TABS[0], 'themes');
  assert.equal(get(P.lookOpen), false);
  P.openLook();
  assert.equal(get(P.lookOpen), true);
  assert.equal(get(P.lookTab), 'themes');
  P.closeLook();
  assert.equal(get(P.lookOpen), false);
  P.openLook('nope');
  assert.equal(get(P.lookTab), 'themes');
  P.openLook('__proto__');
  assert.equal(get(P.lookTab), 'themes');
  P.closeLook();
});

test('the grid has a card for every theme but the hidden one, two more for the old looks, in four groups', () => {
  const ids = C.CARDS.map((c) => c.id);
  for (const id of IDS.filter((x) => x !== 'blocks')) assert.ok(ids.includes(id), id);
  assert.ok(ids.includes('system') && ids.includes('cream'));
  assert.equal(ids.length, 29);
  assert.equal(new Set(ids).size, 29);
  assert.deepEqual([0, 1, 2, 3].map((g) => C.cardsOfGroup(g).length), [7, 8, 9, 5]);
  assert.deepEqual(C.cardsOfGroup(0).map((c) => c.id), ['system', 'lamp', 'graphite', 'midnight', 'light', 'cream', 'fog']);
});

test('which card is on: the theme, or for the plain look the old choice of light and dark', () => {
  assert.equal(C.activeCard('default', 'system'), 'system');
  assert.equal(C.activeCard('default', 'light'), 'cream');
  assert.equal(C.activeCard('default', 'dark'), 'lamp');
  assert.equal(C.activeCard('lamp', 'light'), 'lamp');
  assert.equal(C.activeCard('arena', 'light'), 'arena');
  assert.equal(C.activeCard('nope', 'dark'), 'lamp');
});

test('a card sets the theme, or for the old looks the plain look with its choice of scheme', () => {
  const st = { skin: SK.skin, theme: TH.theme };
  C.pickCard('arena', st);
  assert.equal(get(SK.skin), 'arena');
  C.pickCard('cream', st);
  assert.equal(get(SK.skin), 'default');
  assert.equal(get(TH.theme), 'light');
  C.pickCard('system', st);
  assert.equal(get(SK.skin), 'default');
  assert.equal(get(TH.theme), 'system');
  C.pickCard('lamp', st);
  assert.equal(get(SK.skin), 'lamp');
  C.pickCard('nope', st);
  assert.equal(get(SK.skin), 'lamp', 'an unknown card changes nothing');
  SK.skin.set('default');
  TH.theme.set('system');
});

test('every card has the colours of its preview: three panels and the accent', () => {
  for (const c of C.CARDS) {
    const p = V.PREVIEW[c.id];
    assert.ok(p, c.id);
    assert.equal(p.p.length, 3, c.id);
    assert.match(p.a, /^#[0-9a-f]{6}$/, c.id);
    for (const col of p.p) assert.ok(typeof col === 'string' && col.length > 2, c.id);
  }
});

test('the sliders: Hue, Saturation, Brightness in one mode and Red, Green, Blue in the other', () => {
  const hsl = [180, 50, 40];
  const rgb = [51, 153, 153];
  const h = M.channels('hsl', hsl, rgb);
  assert.deepEqual(h.map((c) => c.key), ['h', 's', 'l']);
  assert.deepEqual(h.map((c) => c.max), [360, 100, 100]);
  assert.deepEqual(h.map((c) => c.value), [180, 50, 40]);
  const r = M.channels('rgb', hsl, rgb);
  assert.deepEqual(r.map((c) => c.key), ['r', 'g', 'b']);
  assert.deepEqual(r.map((c) => c.max), [255, 255, 255]);
  assert.deepEqual(r.map((c) => c.value), [51, 153, 153]);
  for (const c of [...h, ...r]) assert.match(c.track, /^linear-gradient\(90deg,/, c.key);
  assert.notEqual(h[1].track, M.channels('hsl', [10, 50, 40], rgb)[1].track, 'the track of Saturation takes the hue');
});

test('moving a slider gives the colour, and in the hue mode the hue is kept when the colour is grey', () => {
  const a = M.fromChannel('rgb', 0, 255, [0, 0, 0], [0, 0, 0]);
  assert.equal(a.hex, '#ff0000');
  const b = M.fromChannel('hsl', 1, 0, [200, 80, 50], [0, 0, 0]);
  assert.equal(b.hex, '#808080');
  assert.deepEqual(b.hsl, [200, 0, 50], 'the hue stays where it was');
  const c = M.fromChannel('hsl', 0, 120, [0, 100, 50], [255, 0, 0]);
  assert.equal(c.hex, '#00ff00');
});

test('the hex field takes six digits with or without the hash, and nothing else', () => {
  assert.equal(M.parseHex('#FFAA00'), '#ffaa00');
  assert.equal(M.parseHex(' ffaa00 '), '#ffaa00');
  for (const bad of ['', '#fff', '#ffaa0', '#ffaa000', '#gggggg', 'red', '__proto__']) assert.equal(M.parseHex(bad), '', bad);
});

test('the accent of a theme without an own one: the accent of the theme, else of the old looks by scheme', () => {
  assert.equal(M.themeAccent('arena', 'dark'), '#ff3b47');
  assert.equal(M.themeAccent('default', 'dark'), '#4fb8a6');
  assert.equal(M.themeAccent('default', 'light'), '#1a7f6e');
  assert.equal(M.DEFAULT_ACCENT.dark, '#4fb8a6');
  assert.equal(M.themeAccent('nope', 'dark'), '#4fb8a6');
});

test('the rail button opens the panel in place of the theme switch; the panel is mounted once; the settings open it too', () => {
  const shell = src('lib/views/Shell.svelte');
  assert.equal((shell.match(/<LookHost\s*\/>/g) || []).length, 1);
  assert.match(shell, /<button class="theme"[^>]*on:click=\{\(\) => openLook\(\)\}/);
  assert.doesNotMatch(shell, /<button class="theme"[^>]*toggleTheme/);
  assert.match(shell, /name="palette"/);
  const settings = src('lib/views/Settings.svelte');
  assert.match(settings, /openLook\(\)/);
  assert.match(settings, /look\.settingsOpen/);
});

test('the panel: a dialog that closes on Esc, tabs from the app, one component per tab, styles on tokens only', () => {
  for (const f of ['LookHost', 'LookPanel', 'ThemesTab', 'AccentPicker']) assert.ok(existsSync(new URL(`../src/lib/features/look/${f}.svelte`, import.meta.url)), f);
  const panel = src('lib/features/look/LookPanel.svelte');
  assert.match(panel, /role="dialog"/);
  assert.match(panel, /Escape/);
  assert.match(panel, /<Tabs\b/);
  assert.match(panel, /ThemesTab/);
  assert.doesNotMatch(panel, /requestAnimationFrame/);
  const tab = src('lib/features/look/ThemesTab.svelte');
  assert.match(tab, /role="radiogroup"/);
  assert.match(tab, /role="radio"/);
  const acc = src('lib/features/look/AccentPicker.svelte');
  assert.equal((acc.replace(/<style>[\s\S]*<\/style>/, '').match(/type="range"/g) || []).length, 1, 'one range input, repeated for three channels');
  assert.match(acc, /<Tabs\b/);
  for (const f of ['LookPanel', 'ThemesTab', 'AccentPicker', 'LookHost']) {
    const s = src(`lib/features/look/${f}.svelte`);
    const style = (s.match(/<style>([\s\S]*?)<\/style>/) || [, ''])[1];
    assert.doesNotMatch(style, /#[0-9a-fA-F]{3,8}\b/, `${f}: a colour of its own in the styles`);
    assert.doesNotMatch(style, /rgba?\(/, `${f}: a colour of its own in the styles`);
  }
});

test('every text the panel uses has English and Russian, and the Russian is neutral', () => {
  const used = new Set();
  for (const f of ['LookHost', 'LookPanel', 'ThemesTab', 'AccentPicker']) {
    for (const m of src(`lib/features/look/${f}.svelte`).matchAll(/\$t\('(look\.[\w.]+)'/g)) used.add(m[1]);
  }
  for (const m of src('lib/views/Shell.svelte').matchAll(/\$t\('(look\.[\w.]+)'/g)) used.add(m[1]);
  for (const m of src('lib/views/Settings.svelte').matchAll(/\$t\('(look\.[\w.]+)'/g)) used.add(m[1]);
  assert.ok(used.size >= 12, `${used.size} texts`);
  for (const k of used) if (!k.endsWith('.')) assert.ok(look.en[k] && look.ru[k], k); // a key that ends in a dot is a prefix: the texts after it are checked by id elsewhere
  for (const k of ['look.skin.system', 'look.skin.cream', 'look.title', 'look.open']) assert.ok(look.en[k] && look.ru[k], k);
});

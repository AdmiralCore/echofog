import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, all, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// The tab "Themes" on a fake DOM: it mounts (the accent sliders read the colour before anything has run), draws a card per theme
// and three sliders, and the hex field shows the colour in force.

installDom();
fakeClock();
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const { writable } = await import('./svelte-store-stub.mjs');
const picker = await import('../src/lib/accentpicker.js');
const accent = writable('');
const skin = writable('default');
const theme = writable('dark');
const picked = [];
const card = (id) => ({ id, preview: { p: ['#000', '#111', '#222'], a: '#ff3b47' } });
const stubs = {
  '../../i18n/index.js': { t: writable((k) => k) },
  '../../skins.js': { SKIN_GROUPS: [0, 1] },
  '../../skinchoice.js': { cardsOfGroup: (g) => (g === 0 ? [card('lamp'), card('arena')] : [card('fog')]), activeCard: () => 'arena', pickCard: (id) => picked.push(id) },
  '../../stores/skin.js': { skin },
  '../../stores/theme.js': { theme, resolvedTheme: writable('dark') },
  '../../stores/accent.js': { accent },
  '../../accentpicker.js': picker,
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});

const { default: ThemesTab } = await import('../src/lib/features/look/ThemesTab.svelte');
const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); flush(); };

afterEach(() => { unmountAll(); accent.set(''); skin.set('default'); });

test('the tab mounts: a card for each theme of each group, the active one marked, three sliders and a hex field', async () => {
  const { target } = mount(ThemesTab);
  await settle();
  const radios = all(target, (e) => e.attrs.role === 'radio');
  assert.equal(radios.length, 3);
  assert.deepEqual(radios.map((r) => r.attrs['aria-checked']), ['false', 'true', 'false']);
  const ranges = all(target, (e) => e.tagName === 'INPUT' && e.attrs.type === 'range');
  assert.equal(ranges.length, 3);
  assert.deepEqual(ranges.map((r) => r.attrs.max), ['360', '100', '100']);
});

test('with an own accent the sliders and the hex field follow it', async () => {
  accent.set('#ff0000');
  const { target } = mount(ThemesTab);
  await settle();
  const hex = all(target, (e) => e.tagName === 'INPUT' && e.attrs.maxlength === '7')[0];
  assert.equal(hex.value, '#ff0000');
  const ranges = all(target, (e) => e.tagName === 'INPUT' && e.attrs.type === 'range');
  assert.equal(Number(ranges[0].value), 0);
  assert.equal(Number(ranges[1].value), 100);
  assert.equal(Number(ranges[2].value), 50);
});

test('pressing a card puts it on', async () => {
  const { target } = mount(ThemesTab);
  await settle();
  const radios = all(target, (e) => e.attrs.role === 'radio');
  for (const fn of radios[2].handlers.click || []) fn({});
  assert.deepEqual(picked, ['fog']);
});

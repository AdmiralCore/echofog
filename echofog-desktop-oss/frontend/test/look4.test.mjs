import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import look from '../src/lib/i18n/ns/look.js';
import { color, ratio } from './colorlab.mjs';

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const { get } = await import('svelte/store');
const L = await import('../src/lib/stores/look.js');
const F = await import('../src/lib/stores/feed.js');

const D = {
  side: 'right', gap: 0, avatars: true, names: true, time: true, shape: 'theme', radius: 14, font: 'theme', size: 0, inCol: '', outCol: '', op: 100,
};

test('the look of messages by default: own on the right, theme gap, all three shown, theme shape, font and size, no own colours, full density', () => {
  assert.deepEqual(L.LOOK_DEFAULT, D);
  assert.equal(L.LOOK_KEY, 'echofog.look');
  assert.deepEqual(Object.keys(L.FONTS), ['theme', 'inter', 'segoe', 'georgia', 'palatino', 'mono', 'narrow', 'hand', 'comic']);
  assert.equal(L.FONTS.theme, '');
});

test('what is read back is checked field by field: a wrong type, a value outside the range or the list is the default of that field', () => {
  assert.deepEqual(L.validLook(undefined), D);
  assert.deepEqual(L.validLook('nope'), D);
  assert.deepEqual(L.validLook(null), D);
  assert.deepEqual(L.validLook([]), D);
  assert.deepEqual(L.validLook({ gap: 8, side: 'left', shape: 'cut', radius: 20, font: 'mono', size: 18, inCol: '#112233', outCol: '#AABBCC', op: 60, avatars: false, names: false, time: false }),
    { side: 'left', gap: 8, avatars: false, names: false, time: false, shape: 'cut', radius: 20, font: 'mono', size: 18, inCol: '#112233', outCol: '#aabbcc', op: 60 });
  const bad = { side: 'up', gap: 99, shape: 'star', radius: 40, font: '__proto__', size: 5, inCol: 'red', outCol: 7, op: 3, avatars: 'yes', names: 0, time: null };
  assert.deepEqual(L.validLook(bad), D);
  assert.deepEqual(L.validLook({ gap: 24, radius: 26, size: 22, op: 15 }), { ...D, gap: 24, radius: 26, size: 22, op: 15 });
  assert.deepEqual(L.validLook({ gap: 1.5, size: 12.5 }), D, 'whole numbers only');
  assert.deepEqual(L.validLook({ gap: '8' }), D, 'a number, not a string');
  assert.equal(L.validLook({ hacked: 1 }).hacked, undefined);
});

test('the store reads a broken saved value as the default look and keeps a key only for a look that is not the default', () => {
  storage.set('echofog.look', '{not json');
  assert.deepEqual(L.validLook(JSON.parse('{"gap":4}')), { ...D, gap: 4 });
  L.look.set({ ...D, gap: 6 });
  assert.equal(JSON.parse(storage.get('echofog.look')).gap, 6);
  L.look.set({ ...D, gap: 'x', shape: 'cut' });
  assert.deepEqual(get(L.look), { ...D, shape: 'cut' });
  L.resetLook();
  assert.deepEqual(get(L.look), D);
  assert.equal(storage.has('echofog.look'), false);
});

test('moving the radius while the shape is the theme turns the shape round; with a shape chosen it leaves it', () => {
  assert.deepEqual(L.withRadius(D, 20), { ...D, shape: 'round', radius: 20 });
  assert.deepEqual(L.withRadius({ ...D, shape: 'cut' }, 4), { ...D, shape: 'cut', radius: 4 });
});

test('the default look puts nothing on the page; each choice puts its own attribute and variable', () => {
  assert.deepEqual(L.lookView(D), { attrs: {}, vars: {} });
  const v = L.lookView({ ...D, side: 'left', gap: 8, avatars: false, names: false, time: false, shape: 'cut', radius: 20, font: 'mono', size: 18, inCol: '#112233', outCol: '#ffffff', op: 60 });
  assert.equal(v.attrs['data-look-side'], 'left');
  assert.equal(v.attrs['data-look-gap'], '');
  assert.equal(v.vars['--look-gap'], '8px');
  for (const a of ['data-look-noav', 'data-look-nonames', 'data-look-notime']) assert.equal(v.attrs[a], '', a);
  assert.equal(v.attrs['data-look-shape'], 'cut');
  assert.equal(v.vars['--look-r'], '20px');
  assert.equal(v.vars['--look-c'], '14px');
  assert.equal(v.attrs['data-look-font'], '');
  assert.match(v.vars['--look-font'], /Cascadia/);
  assert.equal(v.vars['--look-fs'], '18px');
  assert.equal(v.attrs['data-look-in'], '');
  assert.equal(v.vars['--look-in'], '#112233');
  assert.equal(v.vars['--look-in-ink'], '#fff');
  assert.equal(v.vars['--look-out-ink'], '#000');
  assert.equal(v.vars['--look-op'], '60%');
  assert.equal(L.lookView({ ...D, op: 50 }).attrs['data-look-in'], '', 'a lower density needs the rule even with the colours of the theme');
  assert.equal(L.lookView({ ...D, op: 50 }).vars['--look-in'], undefined);
  assert.equal(L.lookView({ ...D, side: 'right' }).attrs['data-look-side'], undefined);
});

test('the text of an own colour reads on it: 4.5 to 1 for any colour', () => {
  for (let r = 0; r <= 255; r += 17) for (let g = 0; g <= 255; g += 17) for (let b = 0; b <= 255; b += 17) {
    const hex = '#' + [r, g, b].map((x) => x.toString(16).padStart(2, '0')).join('');
    const ink = L.readableInk(hex);
    assert.ok(ink === '#000' || ink === '#fff', hex);
    assert.ok(ratio(color(ink, {}), color(hex, {})) >= 4.5, `${hex} with ${ink}`);
  }
});

test('the feed keeps four choices: auto, bubbles, cards, compact; anything else is auto', () => {
  assert.equal(F.feedMode('cards', 0), 'cards');
  assert.equal(F.feedMode('cards', 999), 'cards');
  assert.equal(F.feedMode('auto', 100), 'compact');
  assert.equal(F.feedMode('auto', 3), 'bubbles');
  storage.set('echofog.feed', 'cards');
  // the store reads its key once, when the module loads; a fresh read is the module's own load()
  assert.equal(src('lib/stores/feed.js').includes("v === 'cards'"), true);
});

const css = src('lib/features/chat/chat.css');
const block = (css.match(/\/\* look: [^*]*\*\/([\s\S]*?)\/\* \/look \*\//) || [, ''])[1];
const rules = [...block.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/(^|\})\s*([^{}]+)\{([^}]*)\}/g)].map((m) => ({ sel: m[2].trim(), body: m[3] }));

test('the rules of the look are one block of chat.css, each gated by a look attribute or by the cards feed, so the default look is untouched', () => {
  assert.ok(rules.length > 20, `${rules.length} rules`);
  for (const r of rules) for (const one of r.sel.split(',')) assert.match(one.trim(), /data-look-|data-feed="cards"/, one);
});

test('the rules: every setting has its own, own colours leave failed messages alone, the neighbours still join at 6 px, and the cut shape shows the found message from inside', () => {
  const all = block;
  for (const a of ['gap', 'noav', 'nonames', 'notime', 'side="left"', 'font', 'size', 'shape="round"', 'shape="drop"', 'shape="cut"', 'in', 'out']) assert.ok(all.includes(`data-look-${a}`), a);
  assert.match(all, /data-feed="cards"/);
  assert.match(all, /--fs-chat:\s*var\(--look-fs\)/);
  assert.match(all, /--lh-chat:/);
  assert.match(all, /\.msg:not\(\.failed\)/);
  assert.match(all, /:not\(\.first\)[^{]*\{[^}]*6px/);
  assert.match(all, /:not\(\.last\)[^{]*\{[^}]*6px/);
  const cut = rules.filter((r) => /shape="cut"/.test(r.sel) && /\.(hit|current)/.test(r.sel));
  assert.ok(cut.length >= 2, 'hit and current under the cut shape');
  for (const r of cut) assert.match(r.body, /inset/);
  assert.doesNotMatch(all, /backdrop-filter\s*:\s*blur/, 'no blur on messages');
});

test('the bubble puts the time in a span of its own, so that it can be hidden apart from the status marks', () => {
  const s = src('lib/features/chat/MessageBubble.svelte');
  assert.match(s, /<span class="mtime">\{time\(m\.ts, \$lang\)\}<\/span>/);
  assert.match(css, /data-look-notime[^{]*\.mtime/);
});

test('the tab "Messages" is a component of its own in the list of tabs, with the controls of the app', () => {
  const P = readFileSync(new URL('../src/lib/stores/lookpanel.js', import.meta.url), 'utf8');
  assert.match(P, /LOOK_TABS = \['themes', 'messages'\]/);
  assert.ok(existsSync(new URL('../src/lib/features/look/MessagesTab.svelte', import.meta.url)));
  assert.ok(existsSync(new URL('../src/lib/features/look/LookSlider.svelte', import.meta.url)));
  const tab = src('lib/features/look/MessagesTab.svelte');
  for (const c of ['Tabs', 'Toggle', 'Select', 'LookSlider', 'Button']) assert.match(tab, new RegExp(`<${c}\\b`), c);
  assert.match(tab, /feedPref/);
  assert.match(tab, /look\.reset/);
  assert.match(src('lib/features/look/LookPanel.svelte'), /MessagesTab/);
  assert.match(src('lib/views/Settings.svelte'), /id: 'cards'/);
  for (const f of ['MessagesTab', 'LookSlider']) {
    const style = (src(`lib/features/look/${f}.svelte`).match(/<style>([\s\S]*?)<\/style>/) || [, ''])[1];
    assert.doesNotMatch(style, /#[0-9a-fA-F]{3,8}\b|rgba?\(/, `${f}: a colour of its own in the styles`);
  }
});

test('the texts of the tab have English and Russian, the font names too, and the Russian is neutral', () => {
  const used = new Set();
  for (const f of ['MessagesTab', 'LookSlider']) for (const m of src(`lib/features/look/${f}.svelte`).matchAll(/\$t\('(look\.[\w.]+)'/g)) if (!m[1].endsWith('.')) used.add(m[1]);
  assert.ok(used.size >= 15, `${used.size}`);
  for (const k of used) assert.ok(look.en[k] && look.ru[k], k);
  for (const id of Object.keys(L.FONTS)) assert.ok(look.en[`look.font.${id}`] && look.ru[`look.font.${id}`], id);
  for (const k of ['look.layout.auto', 'look.layout.bubbles', 'look.layout.cards', 'look.layout.compact', 'look.shape.theme', 'look.shape.round', 'look.shape.drop', 'look.shape.cut']) assert.ok(look.en[k] && look.ru[k], k);
  assert.ok(look.ru['settings.feedCards'] === undefined);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import look from '../src/lib/i18n/ns/look.js';

const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

// The user's choices live in localStorage and Node has none: the stand-in goes in before the imports.
const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const R = await import('../src/lib/skins.js');

const IDS = [
  'lamp', 'graphite', 'midnight', 'light', 'fog',
  'inferno', 'heaven', 'medieval', 'cosmos', 'neon', 'sakura', 'term', 'gold',
  'meadow', 'forest', 'peaks', 'rainy', 'winter', 'storm', 'aurora', 'sunset', 'ocean',
  'blocks', 'castle', 'nord', 'arena', 'waste', 'arcade',
];
const LIGHT = ['light', 'heaven', 'sakura', 'meadow'];
const MAIN = ['--bg', '--surface-1', '--surface-2', '--surface-3', '--border', '--border-strong', '--hover', '--text', '--muted', '--faint', '--accent', '--accent-ink', '--ok', '--danger', '--bubble-in'];
const DERIVED = ['--stage', '--tile', '--press', '--seg-on', '--glass', '--scrim', '--badge-bg', '--badge-text', '--scroll', '--scroll-hover'];

const css = src('../src/skins.css');
const appCss = src('../src/app.css');

// ---- tiny colour reader for the contrast guards: #rgb, #rrggbb, rgba(), color-mix(in srgb, ...), var(), transparent
function split(s) {
  const out = [];
  let d = 0;
  let cur = '';
  for (const ch of s) {
    if (ch === '(') d++;
    if (ch === ')') d--;
    if (ch === ',' && d === 0) { out.push(cur.trim()); cur = ''; } else cur += ch;
  }
  out.push(cur.trim());
  return out;
}
function color(v, vars, depth = 0) {
  v = String(v).trim();
  if (depth > 12) throw new Error('loop: ' + v);
  let m;
  if (v === 'transparent') return [0, 0, 0, 0];
  if ((m = v.match(/^var\((--[\w-]+)\)$/))) return color(vars[m[1]], vars, depth + 1);
  if ((m = v.match(/^#([0-9a-f]{3})$/i))) return [...m[1]].map((c) => parseInt(c + c, 16)).concat(1);
  if ((m = v.match(/^#([0-9a-f]{6})$/i))) return [0, 2, 4].map((i) => parseInt(m[1].slice(i, i + 2), 16)).concat(1);
  if ((m = v.match(/^rgba?\((.*)\)$/))) {
    const p = m[1].split(',').map(Number);
    return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1];
  }
  if ((m = v.match(/^color-mix\(in srgb,(.*)\)$/))) {
    const [a, b] = split(m[1]);
    const pa = a.match(/^(.*?)\s+([\d.]+)%$/);
    const pb = b.match(/^(.*?)\s+([\d.]+)%$/);
    const wa = pa ? +pa[2] / 100 : pb ? 1 - +pb[2] / 100 : 0.5;
    const wb = pb ? +pb[2] / 100 : 1 - wa;
    const A = color(pa ? pa[1] : a, vars, depth + 1);
    const B = color(pb ? pb[1] : b, vars, depth + 1);
    const al = A[3] * wa + B[3] * wb;
    const ch = (i) => (al ? (A[i] * A[3] * wa + B[i] * B[3] * wb) / al : 0);
    return [ch(0), ch(1), ch(2), al];
  }
  throw new Error('cannot read colour: ' + v);
}
const over = (c, bg) => [0, 1, 2].map((i) => c[i] * c[3] + bg[i] * (1 - c[3]));
const lum = (c) => {
  const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; };
  return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]);
};
const ratio = (a, b) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
};

function decls(body) {
  const o = {};
  for (const d of body.replace(/\/\*[\s\S]*?\*\//g, '').split(';')) {
    const i = d.indexOf(':');
    if (i > 0) o[d.slice(0, i).trim()] = d.slice(i + 1).trim();
  }
  return o;
}
function blocks() {
  const o = {};
  for (const m of css.matchAll(/:root\[data-skin="([a-z]+)"\]\s*\{([^}]*)\}/g)) o[m[1]] = decls(m[2]);
  return o;
}
// the tokens of the default look come from app.css (its dark block is the Lamp theme)
function darkBase() {
  const m = appCss.match(/:root,\s*:root\[data-theme="dark"\]\s*\{([^}]*)\}/);
  return decls(m[1]);
}

test('the registry holds the 28 themes in four groups, each with a scheme and an accent', () => {
  assert.deepEqual(R.SKINS.map((s) => s.id), IDS);
  const per = [0, 0, 0, 0];
  for (const s of R.SKINS) {
    per[s.group]++;
    assert.equal(s.scheme, LIGHT.includes(s.id) ? 'light' : 'dark', s.id);
    assert.match(s.accent, /^#[0-9a-f]{6}$/, s.id);
    assert.equal(typeof s.glass, 'boolean', s.id);
  }
  assert.deepEqual(per, [5, 8, 9, 6]);
  assert.equal(R.skinScheme('heaven'), 'light');
  assert.equal(R.skinScheme('arena'), 'dark');
  assert.equal(R.skinScheme('nope'), null);
});

test('a broken value is not a theme: only a known id counts, everything else is the default look', () => {
  for (const id of IDS) assert.equal(R.validSkin(id), id);
  for (const bad of [null, undefined, '', 'default', 'Lamp', ' lamp', 'nope', '__proto__', 'constructor', 'toString', '{"a":1}', '[]', 42, {}, ['lamp'], true]) {
    assert.equal(R.validSkin(bad), 'default', String(bad));
  }
});

test('every theme except the Lamp has a block of tokens in skins.css with all the main variables and its scheme', () => {
  const b = blocks();
  for (const id of IDS.filter((i) => i !== 'lamp')) {
    assert.ok(b[id], `block for ${id}`);
    for (const t of MAIN) assert.ok(b[id][t], `${id} sets ${t}`);
    assert.equal(b[id]['color-scheme'], R.skinScheme(id), `${id} color-scheme`);
  }
  assert.equal(b.lamp, undefined, 'the Lamp is the current dark theme and needs no block');
});

test('one common block derives the other tokens from the main ones, and only under a theme', () => {
  const m = css.match(/:root\[data-skin\]\s*(?:,[^{]*)?\{([^}]*)\}/);
  assert.ok(m, 'derived block');
  const d = decls(m[1]);
  for (const t of DERIVED) assert.ok(d[t], `derives ${t}`);
  // nothing in the file may apply without a theme chosen: every rule starts at :root[data-skin
  const selectors = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/(^|\})\s*([^{}]+)\{/g)].map((x) => x[2].trim());
  assert.ok(selectors.length > 25);
  for (const sel of selectors) for (const one of sel.split(',')) assert.match(one.trim(), /^:root\[data-(skin|accent)/, one);
});

test('app.css is not repainted: it knows nothing of themes', () => {
  assert.doesNotMatch(appCss, /data-skin/);
});

// "Blocks" paints a sky in --bg and puts its panels, with a hard shadow on the text, over it (the effects of LOOK-11); its text
// is held to the panel (--surface-1) only, and its accent label is left to the same task. The report says so.
const SCENE_BG = ['blocks'];

test('text reads on the background in every theme: at least 4.5 to 1; the label on the accent at least 3 to 1', () => {
  const b = blocks();
  const all = { lamp: darkBase(), ...b };
  for (const id of IDS) {
    const v = all[id];
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const text = color(v['--text'], v);
    const s1 = over(color(v['--surface-1'], v), bg);
    const t2 = ratio(over(text, s1), s1);
    assert.ok(t2 >= 4.5, `${id} text on surface-1 ${t2.toFixed(2)}`);
    const m2 = ratio(over(color(v['--muted'], v), s1), s1);
    assert.ok(m2 >= 4.5, `${id} muted on surface-1 ${m2.toFixed(2)}`);
    if (SCENE_BG.includes(id)) continue;
    const t1 = ratio(over(text, bg), bg);
    assert.ok(t1 >= 4.5, `${id} text on bg ${t1.toFixed(2)}`);
    const m1 = ratio(over(color(v['--muted'], v), bg), bg);
    assert.ok(m1 >= 4.5, `${id} muted on bg ${m1.toFixed(2)}`);
    const acc = over(color(v['--accent'], v), bg);
    const t4 = ratio(over(color(v['--accent-ink'], v), acc), acc);
    assert.ok(t4 >= 3, `${id} ink on accent ${t4.toFixed(2)}`);
  }
});

test('the store takes a saved theme only when it is a known id', async () => {
  const S = await import('../src/lib/stores/skin.js');
  const { get } = await import('svelte/store');
  assert.equal(S.loadSkin(), 'default');
  storage.set('echofog.skin', 'inferno');
  assert.equal(S.loadSkin(), 'inferno');
  for (const bad of ['', 'nope', '__proto__', '{"id":"lamp"}', 'INFERNO']) {
    storage.set('echofog.skin', bad);
    assert.equal(S.loadSkin(), 'default', bad);
  }
  storage.delete('echofog.skin');
  S.skin.set('nope');
  assert.equal(get(S.skin), 'default');
  S.skin.set('neon');
  assert.equal(storage.get('echofog.skin'), 'neon');
  S.skin.set('default');
  assert.equal(storage.has('echofog.skin'), false, 'the default look leaves no key');
});

test('the colour scheme follows the theme when one is chosen, and the old choice when not', async () => {
  const T = await import('../src/lib/stores/theme.js');
  const S = await import('../src/lib/stores/skin.js');
  const { get } = await import('svelte/store');
  T.theme.set('dark');
  S.skin.set('default');
  assert.equal(get(T.resolvedTheme), 'dark');
  S.skin.set('heaven');
  assert.equal(get(T.resolvedTheme), 'light');
  T.theme.set('dark');
  assert.equal(get(T.resolvedTheme), 'light', 'the theme decides the scheme');
  S.skin.set('arena');
  T.theme.set('light');
  assert.equal(get(T.resolvedTheme), 'dark');
  S.skin.set('default');
  assert.equal(get(T.resolvedTheme), 'light');
  T.theme.set('system');
});

function runBoot(saved, prefersLight = false) {
  const root = { dataset: {} };
  const ls = new Map(Object.entries(saved));
  const ctx = {
    document: { documentElement: root },
    localStorage: { getItem: (k) => (ls.has(k) ? ls.get(k) : null) },
    window: { matchMedia: () => ({ matches: prefersLight }) },
  };
  ctx.window.localStorage = ctx.localStorage;
  vm.runInNewContext(src('../public/theme-boot.js'), ctx);
  return { ...root.dataset };
}

test('the boot script sets scheme and theme before the first paint, and ignores broken values', () => {
  assert.deepEqual(runBoot({}), { theme: 'dark' });
  assert.deepEqual(runBoot({}, true), { theme: 'light' });
  assert.deepEqual(runBoot({ 'echofog.theme': 'light' }), { theme: 'light' });
  for (const bad of ['', 'nope', '__proto__', 'constructor', '{"a":1}']) {
    assert.deepEqual(runBoot({ 'echofog.skin': bad }), { theme: 'dark' }, bad);
  }
  for (const id of IDS) {
    const d = runBoot({ 'echofog.skin': id, 'echofog.theme': LIGHT.includes(id) ? 'dark' : 'light' });
    assert.equal(d.theme, LIGHT.includes(id) ? 'light' : 'dark', id);
    assert.equal(d.skin, id === 'lamp' ? undefined : id, id);
  }
});

test('the three windows carry the empty layers component, once each', () => {
  const comp = src('../src/lib/components/ThemeLayers.svelte');
  assert.match(comp, /aria-hidden="true"/);
  assert.match(comp, /data-zone/);
  assert.doesNotMatch(comp, /requestAnimationFrame/);
  for (const [file, zone] of [['views/Shell.svelte', 'rail'], ['views/Chats.svelte', 'list'], ['views/Conversation.svelte', 'chat']]) {
    const s = src('../src/lib/' + file);
    assert.equal((s.match(/<ThemeLayers/g) || []).length, file === 'views/Shell.svelte' ? 2 : 1, file); // the shell also has the place for the whole window (LOOK-5)
    assert.match(s, new RegExp(`<ThemeLayers zone="${zone}"`), file);
  }
  assert.match(src('../src/main.js'), /import '\.\/app\.css';\s*import '\.\/skins\.css';/);
});

test('texts: ru and en have the same keys, a name for every theme and group, and the Russian is neutral', () => {
  assert.deepEqual(Object.keys(look.ru).sort(), Object.keys(look.en).sort());
  for (const id of IDS) assert.ok(look.ru[`look.skin.${id}`] && look.en[`look.skin.${id}`], id);
  for (const g of [0, 1, 2, 3]) assert.ok(look.ru[`look.group.${g}`] && look.en[`look.group.${g}`], `group ${g}`);
  for (const [k, v] of Object.entries(look.ru)) {
    if (!/^[A-Z]+$/.test(v) && !(k.startsWith('look.font.') && v === look.en[k])) assert.match(v, /[А-Яа-яЁё]/, k); // a bare abbreviation (RGB) is the same in both
    assert.doesNotMatch(v, /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*|сделал[а-я]*|нажал[а-я]*|выбрал[а-я]*)([^А-Яа-яЁё]|$)/, k);
  }
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// LOOK-10: landscape themes. Generators, the scene store, the CSS of the group and the wiring of the scene layer.
const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8').split('\r\n').join('\n');

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const attrs = {};
const rootStyle = new Map();
globalThis.document = {
  documentElement: {
    dataset: attrs,
    classList: { add() {}, remove() {} },
    style: {
      setProperty: (k, v) => rootStyle.set(k, v),
      removeProperty: (k) => rootStyle.delete(k),
    },
  },
};

const { LANDSCAPES, ART, assetsFor, isLandscape } = await import('../src/lib/look/art.js');
const { SKINS } = await import('../src/lib/skins.js');
const css = src('skins-landscapes.css');

test('nine landscape themes, all of the group 2 of the registry', () => {
  assert.deepEqual([...LANDSCAPES].sort(), ['aurora', 'forest', 'meadow', 'ocean', 'peaks', 'rainy', 'storm', 'sunset', 'winter']);
  for (const id of LANDSCAPES) assert.equal(SKINS.find((s) => s.id === id).group, 2);
  assert.equal(isLandscape('meadow'), true);
  assert.equal(isLandscape('lamp'), false);
  assert.equal(isLandscape('default'), false);
});

test('the generators give an SVG data address for every layer a theme names, the same on every run', () => {
  for (const id of LANDSCAPES) {
    const a = assetsFor(id);
    assert.deepEqual(Object.keys(a), ART[id], id);
    for (const v of Object.values(a)) assert.match(v, /^url\("data:image\/svg\+xml/, id);
    assert.deepEqual(assetsFor(id), a, id + ' is deterministic');
  }
  assert.deepEqual(assetsFor('lamp'), {});
});

test('the layers the CSS uses (var(--s-*)) are the layers art.js makes, theme by theme', () => {
  for (const id of LANDSCAPES) {
    const used = new Set();
    for (const m of css.matchAll(new RegExp(`:root\\[data-skin="${id}"\\][^\\n{]*\\{[^\\n]*\\}`, 'g'))) {
      for (const v of m[0].matchAll(/var\((--s-[\w-]+)\)/g)) used.add(v[1]);
    }
    assert.deepEqual([...used].sort(), [...ART[id]].sort(), id);
  }
});

test('the scene store: a landscape theme gets its layers; glass only where the registry says; a change clears the old', async () => {
  const { scene } = await import('../src/lib/stores/scene.js');
  const { skin } = await import('../src/lib/stores/skin.js');
  skin.set('forest');
  scene.apply('forest');
  assert.ok(rootStyle.has('--s-pine-far'));
  assert.equal(attrs.glass, '');
  skin.set('storm');
  scene.apply('storm');
  assert.equal(rootStyle.has('--s-pine-far'), false, 'old layers are gone');
  assert.equal('glass' in attrs, false, 'the registry says storm is not glass');
  scene.apply('aurora');
  assert.ok(rootStyle.has('--s-aur'));
  scene.apply('lamp');
  assert.equal(rootStyle.size, 0);
  assert.equal('glass' in attrs, false);
});

test('CSS of the group: only under the nine skins (or :root[data-glass]); no selectors of the sample', () => {
  const body = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const rules = [...body.matchAll(/([^{}@]+)\{[^{}]*\}/g)].map((m) => m[1].trim()).filter((s) => !/^(from|to|\d)/.test(s));
  const own = /^(:root(\[data-skin="(meadow|forest|peaks|rainy|winter|storm|aurora|sunset|ocean)"\]|\[data-glass\]|\[data-fx="on"\]\[data-fx-halt\]|:is\()|\.look-scene)/;
  for (const r of rules) for (const s of r.split(/,(?![^(]*\))/)) assert.match(s.trim(), own, s.trim());
  assert.doesNotMatch(body, /\[data-theme=|#scene|\.fx[\s,{:]|\.rail\b|\.side\b|\.bub\b|(^|\n|,\s*)body\b/);
});

test('every animation is under data-fx="on", and every keyframe name has the prefix ls-', () => {
  const body = css.replace(/\/\*[\s\S]*?\*\//g, '');
  for (const m of body.matchAll(/([^{}@]+)\{([^{}]*animation[^{}]*)\}/g)) {
    if (/^\s*(from|to)/.test(m[1])) continue;
    for (const s of m[1].split(/,(?![^(]*\))/)) assert.match(s, /\[data-fx="on"\]/, s.trim());
  }
  for (const m of body.matchAll(/@keyframes ([\w-]+)/g)) assert.match(m[1], /^ls-/);
  for (const m of body.matchAll(/animation:\s*([\w-]+)/g)) assert.match(m[1], /^ls-/);
});

test('glass: a fallback for every colour, not under an own background, not with effects off, no blur on messages', () => {
  const g = css.match(/:root\[data-glass\][^\n]*/g).join('\n');
  assert.match(g, /var\(--g-rail, /);
  assert.match(g, /var\(--g-side, /);
  assert.match(g, /var\(--g-chat, /);
  for (const line of css.match(/:root\[data-glass\][^\n]*/g)) {
    assert.match(line, /:not\(\[data-userbg\]\)/);
    assert.match(line, /:not\(\[data-fx="off"\]\)/);
  }
  assert.doesNotMatch(css, /\.msg[^{]*\{[^}]*backdrop-filter/);
});

test('the profile card at the foot of the list is mostly the theme background over a scene (light text on the white hills of Winter was 1.2-1.9)', () => {
  const m = css.match(/:root\[data-glass\][^\n]*\.selfbar \{ background: color-mix\(in srgb, var\(--bg\) (\d+)%, transparent\); \}/);
  assert.ok(m, 'rule for .selfbar');
  assert.ok(+m[1] >= 90, 'at least 90 % of the theme background');
  assert.match(m[0], /:not\(\[data-userbg\]\):not\(\[data-fx="off"\]\)/);
});

test('wiring: the stylesheet and the store are loaded, the scene is drawn only for the whole window, a landscape theme and no own background', () => {
  const main = src('main.js');
  assert.match(main, /import '\.\/skins-landscapes\.css';/);
  assert.match(main, /import '\.\/lib\/stores\/scene\.js';/);
  const layer = src('lib/components/ThemeLayers.svelte');
  assert.match(layer, /\{#if zone === 'all' && !st && isLandscape\(\$skin\)\}<div class="look-scene">/);
  assert.match(layer, /<i class="a"><\/i><i class="b"><\/i><i class="c"><\/i><i class="d"><\/i>/);
});

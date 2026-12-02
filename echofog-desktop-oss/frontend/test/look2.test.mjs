import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { color, over, ratio, decls, skinBlocks, darkBase, lightBase, rd } from './colorlab.mjs';

// The user's choices live in localStorage and Node has none; <html> is a stand-in that records what is set on it.
const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
function fakeRoot() {
  const props = new Map();
  return {
    dataset: {},
    props,
    classList: { add() {}, remove() {} },
    style: { setProperty: (k, v) => props.set(k, v), removeProperty: (k) => props.delete(k), getPropertyValue: (k) => props.get(k) || '' },
  };
}
const root = fakeRoot();
globalThis.document = { documentElement: root };

const C = await import('../src/lib/color.js');
const A = await import('../src/lib/accent.js');
const S = await import('../src/lib/stores/accent.js');
const K = await import('../src/lib/stores/skin.js');
const { get } = await import('svelte/store');

const css = rd('../src/skins.css');
const appCss = rd('../src/app.css');
const blocks = skinBlocks(css);
const bases = { lamp: darkBase(appCss), cream: lightBase(appCss), ...blocks };
const EXTREMES = ['#000000', '#ffffff', '#ff0000', '#ffd400', '#0000ff', '#808080', '#4fb8a6', '#123456', '#ffe4e1'];
const px = (hex) => color(hex, {});

function derivedBlock() {
  for (const m of css.matchAll(/(:root\[data-skin\][^{]*)\{([^}]*)\}/g)) if (m[2].includes('--accent-soft')) return { sel: m[1], d: decls(m[2]) };
  return { sel: '', d: {} };
}

test('colour helpers: hex, rgb and hsl go there and back; the ink is dark on a light fill and light on a dark one', () => {
  assert.deepEqual(C.hex2rgb('#4fb8a6'), [79, 184, 166]);
  assert.deepEqual(C.hex2rgb('#fff'), [255, 255, 255]);
  assert.equal(C.rgb2hex([79, 184, 166]), '#4fb8a6');
  for (const h of ['#4fb8a6', '#ff0000', '#123456', '#808080']) {
    const back = C.rgb2hex(C.hsl2rgb(C.rgb2hsl(C.hex2rgb(h))));
    const [a, b] = [C.hex2rgb(h), C.hex2rgb(back)];
    for (let i = 0; i < 3; i++) assert.ok(Math.abs(a[i] - b[i]) <= 3, `${h} -> ${back}`);
  }
  assert.equal(C.ink([255, 255, 255]), '#111');
  assert.equal(C.ink([0, 0, 0]), '#fff');
});

test('an own accent is a #rrggbb colour or nothing: anything else is the colour of the theme', () => {
  assert.equal(A.validAccent('#4fb8a6'), '#4fb8a6');
  assert.equal(A.validAccent('#4FB8A6'), '#4fb8a6');
  assert.equal(A.validAccent('#FFF'), '#ffffff');
  for (const bad of [null, undefined, '', 'red', '#12', '#12345', '#gggggg', '4fb8a6', 'rgb(1,2,3)', '#4fb8a6;x', '__proto__', 42, {}, ['#fff'], true]) {
    assert.equal(A.validAccent(bad), '', String(bad));
  }
});

test('the accent text is mixed toward the text colour until it reads on the background: 4.5 to 1, in every theme and for any accent', () => {
  for (const [id, v] of Object.entries(bases)) {
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const s1 = over(color(v['--surface-1'], v), bg);
    const text = over(color(v['--text'], v), s1);
    for (const hex of EXTREMES) {
      const fg = A.readableFg(hex, s1.map(Math.round), text.map(Math.round), bg.map(Math.round));
      const r = ratio(px(fg), s1);
      assert.ok(r >= 4.5, `${id} ${hex} -> ${fg}: ${r.toFixed(2)} on the panel`);
      if (ratio(text, bg) >= 4.5) assert.ok(ratio(px(fg), bg) >= 4.5, `${id} ${hex} -> ${fg}: ${ratio(px(fg), bg).toFixed(2)} on the background`);
    }
  }
  // an accent that already reads is kept as it is
  assert.equal(A.readableFg('#ffffff', [0, 0, 0], [255, 255, 255]), '#ffffff');
});

test('the tokens of an own accent: the colour, the ink by brightness, the readable text', () => {
  const t = A.accentTokens('#ffd400', { bg: [19, 22, 27], text: [233, 237, 242] });
  assert.equal(t['--accent'], '#ffd400');
  assert.equal(t['--accent-ink'], '#111');
  assert.ok(ratio(px(t['--accent-fg']), px('#13161b')) >= 4.5);
  assert.equal(A.accentTokens('#102030', { bg: [19, 22, 27], text: [233, 237, 242] })['--accent-ink'], '#fff');
});

test('the common block works the soft tint, ring, hover, text and own bubbles out from --accent, under a theme or an own accent', () => {
  const { sel, d } = derivedBlock();
  assert.match(sel, /:root\[data-accent\]/);
  for (const t of ['--accent-soft', '--accent-ring', '--accent-hover', '--accent-fg', '--bubble-out', '--bubble-out-text']) assert.ok(d[t], t);
  for (const t of ['--accent-soft', '--accent-ring', '--accent-hover', '--accent-fg', '--bubble-out']) assert.match(d[t], /var\(--accent\)/, t);
});

function tokens(id, accentHex) {
  const v = { ...derivedBlock().d, ...bases[id] };
  if (accentHex) v['--accent'] = accentHex;
  const sub = (s) => s.replace(/var\(--out-mix,\s*([^)]*)\)/g, (_, f) => v['--out-mix'] || f);
  for (const k of Object.keys(v)) v[k] = sub(v[k]);
  return v;
}

test('the accent text of every theme reads on its background and panel at the colour of the theme: 4.5 to 1', () => {
  for (const id of Object.keys(bases)) {
    const v = id === 'lamp' || id === 'cream' ? bases[id] : tokens(id);
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const s1 = over(color(v['--surface-1'], v), bg);
    const fg = color(v['--accent-fg'], v);
    const onPanel = ratio(over(fg, s1), s1);
    assert.ok(onPanel >= 4.5, `${id} accent text on panel ${onPanel.toFixed(2)}`);
    if (id === 'blocks') continue; // the sky is its --bg, see look1.test.mjs
    const onBg = ratio(over(fg, bg), bg);
    assert.ok(onBg >= 4.5, `${id} accent text on bg ${onBg.toFixed(2)}`);
  }
});

test('the text of an own bubble reads on it, for every theme and any accent', () => {
  for (const id of Object.keys(blocks)) {
    for (const hex of [null, ...EXTREMES]) {
      const v = tokens(id, hex);
      const bg = over(color(v['--bg'], v), [0, 0, 0]);
      const bub = over(color(v['--bubble-out'], v), bg);
      let txt = over(color(v['--bubble-out-text'], v), bub);
      const ink = A.bubbleInk(bub, txt); // what the store sets when the text of the theme does not read
      if (ink) txt = px(ink);
      const r = ratio(txt, bub);
      assert.ok(r >= 4.5, `${id} ${hex || 'own colour'}: text on own bubble ${r.toFixed(2)}`);
    }
  }
});

test('the store takes a saved accent only when it is a colour, and keeps no key for the colour of the theme', () => {
  assert.equal(S.loadAccent(), '');
  storage.set('echofog.accent', '#FFD400');
  assert.equal(S.loadAccent(), '#ffd400');
  for (const bad of ['', 'red', '{"a":1}', '#12', '__proto__', '#ffd400 ']) {
    storage.set('echofog.accent', bad);
    assert.equal(S.loadAccent(), '', bad);
  }
  storage.delete('echofog.accent');
  S.accent.set('nope');
  assert.equal(get(S.accent), '');
  assert.equal(storage.has('echofog.accent'), false);
  S.accent.set('#3366ff');
  assert.equal(storage.get('echofog.accent'), '#3366ff');
  S.accent.set('');
  assert.equal(storage.has('echofog.accent'), false);
});

test('an own accent lands on <html> as the variable --accent with its ink and text, and goes with "as in the theme"; it outlives a change of theme', async () => {
  S.setColorProbe(() => ({ bg: [19, 22, 27], text: [233, 237, 242] }));
  S.accent.set('#ffd400');
  assert.equal(root.props.get('--accent'), '#ffd400');
  assert.equal(root.props.get('--accent-ink'), '#111');
  assert.ok(ratio(px(root.props.get('--accent-fg')), px('#13161b')) >= 4.5);
  assert.equal(root.dataset.accent, 'custom');
  K.skin.set('inferno');
  await Promise.resolve();
  assert.equal(root.props.get('--accent'), '#ffd400', 'a theme does not take it away');
  K.skin.set('default');
  S.accent.set('');
  assert.equal(root.props.has('--accent'), false);
  assert.equal(root.props.has('--accent-ink'), false);
  assert.equal(root.props.has('--accent-fg'), false);
  assert.equal(root.dataset.accent, undefined);
});

function runBoot(saved) {
  const r = fakeRoot();
  const ls = new Map(Object.entries(saved));
  const ctx = {
    document: { documentElement: r },
    localStorage: { getItem: (k) => (ls.has(k) ? ls.get(k) : null) },
    window: { matchMedia: () => ({ matches: false }) },
  };
  vm.runInNewContext(rd('../public/theme-boot.js'), ctx);
  return r;
}

test('the boot script puts a saved accent and its ink on <html> before the first paint, and ignores a broken one', () => {
  const ok = runBoot({ 'echofog.accent': '#ffd400', 'echofog.skin': 'neon' });
  assert.equal(ok.props.get('--accent'), '#ffd400');
  assert.equal(ok.props.get('--accent-ink'), '#111');
  assert.equal(ok.dataset.accent, 'custom');
  assert.equal(ok.dataset.skin, 'neon');
  assert.equal(runBoot({ 'echofog.accent': '#102030' }).props.get('--accent-ink'), '#fff');
  assert.equal(runBoot({ 'echofog.accent': '#ABC' }).props.get('--accent'), '#aabbcc');
  for (const bad of ['', 'red', '#12', '__proto__', '{"a":1}', '#fffffff']) {
    const r = runBoot({ 'echofog.accent': bad });
    assert.equal(r.props.size, 0, bad);
    assert.equal(r.dataset.accent, undefined, bad);
  }
});

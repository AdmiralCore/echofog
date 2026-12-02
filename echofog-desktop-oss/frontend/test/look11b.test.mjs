import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// LOOK-11b (acceptance of LOOK-11): F1 the systems of "all" are drawn in every isolated zone (the layer of the shell is not isolated
// and sits under opaque panels, so nothing drawn there is seen); F2 the pennants of Castle hang under the icons of the list header;
// F3 "Blocks": every surface that carries text holds 4.5 to 1 for the text, the muted text and the avatar initials.
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');
const css = src('skins.css');
const at = css.indexOf('/* LOOK-11:');
const section = at < 0 ? '' : css.slice(at);
const strip = (t) => t.replace(/\/\*[\s\S]*?\*\//g, '');
function rulesOf(text) {
  const out = [];
  const re = /([^{}]+)\{((?:[^{}]|\{[^{}]*\})*)\}/g;
  let m;
  while ((m = re.exec(strip(text)))) out.push({ sel: m[1].trim(), body: m[2] });
  return out;
}
const rules11 = rulesOf(section).filter((r) => !r.sel.startsWith('@'));

// ---- F1 ---------------------------------------------------------------------------------------------------------------
test('F1: a system of "all" is drawn in every zone that is isolated, once per zone; the layer of the shell draws no particles', async () => {
  const P = await import('../src/lib/effects/particles.js');
  for (const z of P.ZONES) assert.ok(P.systemsFor('cosmos', z).some((s) => s.kind === 'star'), `cosmos ${z}`);
  for (const id of ['term', 'peaks', 'rainy', 'winter', 'nord', 'waste', 'arcade']) {
    for (const z of P.ZONES) assert.ok(P.systemsFor(id, z).some((s) => s.zones === 'all'), `${id} ${z}`);
  }
  for (const id of Object.keys(P.FX_TABLE)) assert.deepEqual(P.systemsFor(id, 'all'), [], `${id}: nothing in the layer of the shell`);
  // a zone still keeps out the systems that do not name it
  assert.ok(!P.systemsFor('cosmos', 'rail').some((s) => s.kind === 'comet'));
  assert.deepEqual(P.systemsFor('nope', 'chat'), []);
});

test('F1: a system of "all" is counted by the area of the zone, so three zones together hold what the window should', async () => {
  const P = await import('../src/lib/effects/particles.js');
  const win = { w: 1200, h: 800 };
  const sys = P.systemsFor('winter', 'rail')[0];
  const parts = [{ w: 72, h: 800 }, { w: 320, h: 800 }, { w: 808, h: 800 }].map((b) => P.countFor(sys, { x: 0, y: 0, ...b }, win));
  const total = parts.reduce((a, b) => a + b, 0);
  assert.ok(total >= 140 && total <= 160, `total ${total}`);
});

test('F1: stacking: each zone is isolated, holds its own layer as a child at z-index -1, and the layer of the shell is not the one that carries particles', () => {
  const iso = rulesOf(css).find((r) => /isolation\s*:\s*isolate/.test(r.body));
  assert.ok(iso);
  for (const z of ['.shell > nav', '.chats aside', '.chat-screen']) assert.ok(iso.sel.includes(z), z);
  const lay = rulesOf(css).find((r) => /^:root\[data-skin\]\s+\.look-layers$/.test(r.sel));
  assert.ok(lay && /z-index\s*:\s*-1/.test(lay.body));
  // each layer is a direct child of the element that is isolated (the last element of the zone, so it is a child, not a sibling)
  const inside = (file, open, layer) => {
    const s = src(file);
    const from = s.search(open);
    assert.ok(from >= 0, `${file} ${open}`);
    assert.ok(s.indexOf(layer, from) > from, `${file}: ${layer} after ${open}`);
  };
  inside('lib/views/Shell.svelte', /<nav class:rail/, '<ThemeLayers zone="rail" />');
  inside('lib/views/Chats.svelte', /<aside/, '<ThemeLayers zone="list" />');
  inside('lib/views/Conversation.svelte', /class="chat-screen/, '<ThemeLayers zone="chat" />');
  const shell = src('lib/views/Shell.svelte');
  assert.ok(!/\.shell\s*\{[^}]*isolation/.test(shell), 'the shell itself is not what is isolated');
});

// ---- F2 ---------------------------------------------------------------------------------------------------------------
test('F2: the pennants of Castle hang below the header of the list (56 px), not over its icons', () => {
  assert.ok(at > 0, 'marker');
  const pen = rules11.filter((r) => /castle/.test(r.sel) && /clip-path\s*:\s*polygon\(0 0,100% 0,100% 100%,50% 78%/.test(r.body));
  assert.ok(pen.length >= 1);
  for (const r of pen) {
    const m = /(^|;)\s*top\s*:\s*(\d+)px/.exec(r.body);
    assert.ok(m && Number(m[2]) >= 56, r.sel.slice(0, 80));
  }
});

// ---- F3 ---------------------------------------------------------------------------------------------------------------
const hex = (h) => { const n = h.replace('#', ''); const f = n.length === 3 ? n.replace(/./g, '$&$&') : n; return [0, 2, 4].map((i) => parseInt(f.slice(i, i + 2), 16)); };
const lum = (c) => { const [r, g, b] = c.map((v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; }); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
const token = (name) => {
  const blk = /:root\[data-skin="blocks"\]\s*\{([\s\S]*?)\n\}/.exec(css);
  const m = new RegExp(`${name}\\s*:\\s*(#[0-9a-fA-F]{3,6})`).exec(blk[1]);
  return m && hex(m[1]);
};

test('F3: "Blocks": text and muted text hold 4.5 to 1 on every surface (1, 2 and 3), not on the first only', () => {
  const text = token('--text');
  const muted = token('--muted');
  const faint = token('--faint');
  for (const s of ['--surface-1', '--surface-2', '--surface-3']) {
    const bg = token(s);
    assert.ok(bg, s);
    assert.ok(ratio(text, bg) >= 4.5, `${s} text ${ratio(text, bg).toFixed(2)}`);
    assert.ok(ratio(muted, bg) >= 4.5, `${s} muted ${ratio(muted, bg).toFixed(2)}`);
    assert.ok(ratio(faint, bg) >= 4.5, `${s} faint ${ratio(faint, bg).toFixed(2)}`);
  }
});

test('F3: "Blocks": the bars that sit on the surfaces (offline banner, own bar) are on the dark surface, the avatar initials are dark, the quote is on a dark veil', () => {
  assert.ok(at > 0, 'marker');
  const rules = rules11.filter((r) => r.sel.includes('[data-skin="blocks"]'));
  const find = (re) => rules.find((r) => re.test(r.sel));
  const bar = find(/\.selfbar/);
  assert.ok(bar && /background\s*:\s*#3a3a3a/.test(bar.body), 'own bar');
  assert.ok(find(/\.banner/) && /background\s*:\s*#3a3a3a/.test(find(/\.banner/).body), 'banner');
  const av = find(/\.avatar \.text-white/);
  assert.ok(av && /(^|;)\s*color\s*:\s*#1[0-9a-f]{2}/i.test(av.body) && /text-shadow\s*:\s*none/.test(av.body), 'avatar initials');
  const q = find(/\.quote/);
  assert.ok(q && /background\s*:\s*rgba\(0,\s*0,\s*0,\s*\.[3-9]/.test(q.body), 'quote veil');
  const qb = rules.find((r) => /\.quote b/.test(r.sel));
  assert.ok(qb && /color\s*:\s*#fff/i.test(qb.body), 'quote name');
  const search = find(/\.search$/);
  assert.ok(search && !/background\s*:\s*#8b8b8b/i.test(search.body), 'search field no longer on the light grey');
});

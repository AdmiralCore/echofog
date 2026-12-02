import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// LOOK-11: the six themes "in the spirit of games" (blocks, castle, nord, arena, waste, arcade), "Blocks" back in the panel with
// panels that carry its text, and the zone "all" (the whole-window layer of the shell) that draws the "all" systems only once.
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const css = readFileSync(new URL('../src/skins.css', import.meta.url), 'utf8');
const fxCss = readFileSync(new URL('../src/effects.css', import.meta.url), 'utf8');
const MARK = '/* LOOK-11: effects of the themes in the spirit of games */';
const at = css.indexOf(MARK);
const section = at < 0 ? '' : css.slice(at);
const IDS = ['blocks', 'castle', 'nord', 'arena', 'waste', 'arcade'];

function rulesOf(text) {
  const flat = text.replace(/\/\*[\s\S]*?\*\//g, '');
  const out = [];
  const re = /([^{}]+)\{((?:[^{}]|\{[^{}]*\})*)\}/g;
  let m;
  while ((m = re.exec(flat))) out.push({ sel: m[1].trim(), body: m[2] });
  return out;
}
const plain = rulesOf(section).filter((r) => !r.sel.startsWith('@'));
const of = (id) => plain.filter((r) => r.sel.split(',').some((s) => s.includes(`[data-skin="${id}"]`)));

test('the block of LOOK-11 exists and every one of the six themes has rules in it', () => {
  assert.ok(at > 0, 'marker');
  for (const id of IDS) assert.ok(of(id).length >= 4, id);
});

test('nothing of the default look is touched: every selector starts with one of the six themes', () => {
  for (const r of plain) {
    for (const s of r.sel.split(',')) {
      assert.match(s.trim(), /^:root\[data-skin="(blocks|castle|nord|arena|waste|arcade)"\](\[data-fx="on"\])?/, s.trim().slice(0, 90));
    }
  }
});

test('no selector of the sample is left, no blur, no outside names', () => {
  const body = section.replace(/\/\*[\s\S]*?\*\//g, '');
  assert.doesNotMatch(body, /(^|[\s,>])\.fx\b|\.bub\b|#app\b|#scene|\[data-theme=|\.callw|\.av\.speaking/);
  assert.doesNotMatch(body, /backdrop-filter\s*:\s*(?!none)/);
  assert.doesNotMatch(section, /minecraft|zelda|mario|pacman|fallout|skyrim|witcher|doom|quake|tetris/i);
  assert.doesNotMatch(body, /var\(--s-[a-z-]+\)/, 'the art of the sample is not in the app: no var(--s-*) left');
});

test('animations: only under data-fx="on", every name has keyframes in effects.css, nothing flashes faster than 3 times a second', () => {
  assert.ok(at > 0, 'marker');
  assert.doesNotMatch(section, /@keyframes/, 'keyframes live in effects.css');
  const kf = new Set([...fxCss.matchAll(/@keyframes\s+([\w-]+)/g)].map((m) => m[1]));
  let n = 0;
  for (const r of plain) {
    for (const d of r.body.split(';')) {
      const m = /^\s*animation\s*:\s*([\w-]+)\s+([\d.]+)(m?s)/i.exec(d);
      if (!m) continue;
      n++;
      assert.match(r.sel, /\[data-fx="on"\]/, r.sel.slice(0, 80));
      assert.ok(kf.has(m[1]), `keyframes ${m[1]}`);
      const sec = m[3] === 'ms' ? Number(m[2]) / 1000 : Number(m[2]);
      assert.ok(sec >= 0.34, `${m[1]} ${sec}s`);
    }
  }
  assert.ok(n >= 6, 'the animated parts are there');
});

test('"Blocks" is in the panel again: not hidden, and its sky is painted on the body, not in --bg', async () => {
  const { SKINS } = await import('../src/lib/skins.js');
  const b = SKINS.find((s) => s.id === 'blocks');
  assert.ok(b && !b.hidden);
  const sky = of('blocks').find((r) => /body$/.test(r.sel.trim()) && /gradient/.test(r.body));
  assert.ok(sky, 'sky on the body');
  const { CARDS } = await import('../src/lib/skinchoice.js');
  assert.ok(CARDS.some((c) => c.id === 'blocks'));
});

test('"Blocks": the text sits on panels with a shadow, the label on the accent is the dark ink', () => {
  assert.ok(at > 0, 'marker');
  const rules = of('blocks');
  const shadow = rules.find((r) => /body$/.test(r.sel.trim()) && /text-shadow/.test(r.body));
  assert.ok(shadow, 'hard shadow under the text');
  for (const z of ['.chat-screen', '.shell > nav', '.chats aside']) {
    const p = rules.find((r) => r.sel.trim().endsWith(z) && /background/.test(r.body));
    assert.ok(p, `panel ${z}`);
    // a veil that is dark enough for white text over the lightest sky (#a9d1f7)
    const a = /rgba\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*,\s*([\d.]+)\)/.exec(p.body);
    assert.ok(a ? Number(a[1]) >= 0.5 : true, `${z} veil`);
  }
  for (const r of rules) {
    if (/\.ui-btn\.primary|\.cnt/.test(r.sel)) assert.doesNotMatch(r.body, /(^|;)\s*color\s*:\s*#fff/i, r.sel.slice(0, 80));
  }
});

test('selection shadows of a message survive: the hit and the current one are set again, and nothing clips them', () => {
  assert.ok(at > 0, 'marker');
  for (const id of IDS) {
    const rules = of(id);
    const own = rules.filter((r) => r.sel.split(',').some((s) => /\.chat-screen \.msg$/.test(s.trim())));
    const shadows = own.some((r) => /box-shadow/.test(r.body));
    const clips = own.some((r) => /clip-path/.test(r.body));
    if (!shadows && !clips) continue;
    for (const k of ['hit', 'current']) {
      const r = rules.find((x) => x.sel.split(',').some((s) => s.trim().endsWith(`.chat-screen .msg.${k}`)));
      assert.ok(r, `${id} .msg.${k}`);
      if (shadows) assert.match(r.body, /box-shadow\s*:[^;]*var\(--accent/, `${id} ${k} shadow`);
      if (clips) assert.match(r.body, /clip-path\s*:\s*none/, `${id} ${k} clip`);
    }
  }
});

test('a clipped shape does not clip the focus ring: the controls drop the clip when focused', () => {
  const rules = of('arena');
  const clipped = rules.filter((r) => /clip-path\s*:\s*polygon/.test(r.body) && /\.ui-btn\.primary|\.search/.test(r.sel));
  assert.ok(clipped.length, 'clipped controls');
  const off = rules.find((r) => /:focus-visible|:focus-within/.test(r.sel) && /clip-path\s*:\s*none/.test(r.body));
  assert.ok(off, 'focus drops the clip');
});

test('the textures are plain gradients, so nothing is fetched', () => {
  assert.ok(at > 0, 'marker');
  assert.doesNotMatch(section, /url\(/);
});

// ---- the zone "all": the whole-window layer draws the "all" systems once, the other layers do not draw them ----------------
test('zone all holds the systems of all, a zone holds only the systems that name it', async () => {
  const P = await import('../src/lib/effects/particles.js');
  assert.deepEqual(P.systemsFor('winter', 'all').map((s) => s.kind + s.n), ['snow150']);
  assert.deepEqual(P.systemsFor('winter', 'list').map((s) => s.kind + s.n), ['snow16']);
  assert.deepEqual(P.systemsFor('winter', 'rail'), []);
  assert.deepEqual(P.systemsFor('cosmos', 'all').map((s) => s.kind), ['star']);
  assert.deepEqual(P.systemsFor('cosmos', 'chat').map((s) => s.kind), ['comet']);
  assert.deepEqual(P.systemsFor('cosmos', 'rail'), []);
  assert.deepEqual(P.systemsFor('inferno', 'all'), []);
  assert.deepEqual(P.systemsFor('nord', 'chat'), []);
  assert.deepEqual(P.systemsFor('nord', 'all').map((s) => s.kind), ['snow']);
  assert.deepEqual(P.systemsFor('nope', 'all'), []);
});

test('a system of all is counted for the window, so the layer of the whole window gets all of it', async () => {
  const P = await import('../src/lib/effects/particles.js');
  const sys = P.systemsFor('winter', 'all')[0];
  const s = P.buildSystem(sys, { x: 0, y: 0, w: 1200, h: 800 }, { w: 1200, h: 800 });
  assert.equal(s.P.length, 150);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { color, over, ratio, decls, skinBlocks, darkBase, lightBase, rd } from './colorlab.mjs';

// LOOK-12b: the secondary text of a chat now reads in the DEFAULT look too (the Lamp and the light base): a deliberate step away from
// "the look without a theme is exactly app.css" (ТЗ §7), decided by the architect: legibility first. What the default look changes:
//   chat.css: .meta / .gone-text / .fail-note.pend / .msg .sub / .msg .note and the header line of a chat (.title p) go from --faint to
//             --text-sub (a mix of --muted and --text); on an own bubble .meta / .edited / .sub / .note take the text colour of the bubble;
//             .title p.online goes from --ok to --ok-text; the author of a quoted answer (.quote b) from --accent-fg to --accent-fg-sub.
//   Avatar.svelte: the letters of the avatar are black where white does not read (4.5), white otherwise.
//   app.css: three new tokens on :root (--text-sub, --ok-text, --accent-fg-sub). Nothing else of the default look is touched.
const app = rd('../src/app.css').replace(/\/\*[\s\S]*?\*\//g, '');
const chat = rd('../src/lib/features/chat/chat.css').replace(/\/\*[\s\S]*?\*\//g, '');
const skins = rd('../src/skins.css').replace(/\/\*[\s\S]*?\*\//g, '');
const avatar = rd('../src/lib/components/ui/Avatar.svelte');
const blocks = skinBlocks(skins);
const dark = darkBase(rd('../src/app.css'));
const light = lightBase(rd('../src/app.css'));

const rootTokens = (() => {
  for (const m of app.matchAll(/(^|\n):root\s*\{([^}]*)\}/g)) if (m[2].includes('--text-sub')) return decls(m[2]);
  return {};
})();
const skinCommon = (() => {
  const d = {};
  for (const m of skins.matchAll(/(:root\[data-skin\][^{]*)\{([^}]*)\}/g)) if (!/="/.test(m[1])) Object.assign(d, decls(m[2]));
  return d;
})();

test('app.css has the three derived tokens on :root, the common block of the themes has them too', () => {
  for (const t of ['--text-sub', '--ok-text', '--accent-fg-sub']) {
    assert.ok(rootTokens[t], t + ' on :root');
    assert.ok(skinCommon[t], t + ' in the common block of skins.css');
  }
});

function sets() {
  const out = [['lamp', { ...rootTokens, ...dark }], ['light base', { ...rootTokens, ...light }]];
  for (const id of Object.keys(blocks)) if (id !== 'blocks') out.push([id, { ...skinCommon, ...blocks[id] }]);
  return out;
}

test('secondary text and the "online" line read (4.5) on the page, the panel and the incoming bubble: the default look and every theme', () => {
  for (const [id, v] of sets()) {
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const surf = over(color(v['--surface-1'], v), bg);
    const bin = over(color(v['--bubble-in'], v), bg);
    for (const tok of ['--text-sub', '--ok-text']) {
      for (const [name, base] of [['bg', bg], ['surface-1', surf], ['bubble-in', bin]]) {
        const r = ratio(over(color(v[tok], v), base), base);
        assert.ok(r >= 4.5, `${id}: ${tok} on ${name} ${r.toFixed(2)}`);
      }
    }
  }
});

test('the author of a quoted answer reads on the soft tint of the accent over the incoming bubble, every theme and the default look', () => {
  for (const [id, v] of sets()) {
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const bin = over(color(v['--bubble-in'], v), bg);
    const soft = color(v['--accent-soft'] || 'color-mix(in srgb, ' + v['--accent'] + ' 17%, transparent)', v);
    const q = over(soft, bin);
    const r = ratio(over(color(v['--accent-fg-sub'], v), q), q);
    assert.ok(r >= 4.5, `${id}: quote author ${r.toFixed(2)}`);
  }
});

test('chat.css: the rules of the default look', () => {
  const rules = [...chat.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ sel: m[1].trim(), body: m[2] }));
  const has = (re, body) => rules.some((r) => re.test(r.sel) && body.test(r.body));
  assert.ok(has(/^\.chat-screen \.meta$/, /color:\s*var\(--text-sub\)/));
  assert.ok(has(/\.chat-screen \.gone-text/, /color:\s*var\(--text-sub\)/));
  assert.ok(has(/\.chat-screen \.fail-note\.pend/, /color:\s*var\(--text-sub\)/));
  assert.ok(has(/\.chat-screen \.title p$/, /color:\s*var\(--text-sub\)/));
  assert.ok(has(/\.chat-screen \.title p\.online/, /color:\s*var\(--ok-text\)/));
  assert.ok(has(/\.chat-screen \.quote b/, /color:\s*var\(--accent-fg-sub\)/));
  for (const part of ['.meta', '.edited', '.sub', '.note']) {
    assert.ok(rules.some((r) => r.sel.includes('.mrow.mine') && r.sel.includes(part + ',') || r.sel.endsWith('.mrow.mine .msg ' + part)), 'own bubble ' + part);
  }
  assert.ok(has(/\.msg \.sub/, /color:\s*var\(--text-sub\)/));
  assert.ok(has(/\.msg \.note/, /color:\s*var\(--text-sub\)/));
});

test('the quote author inside an own bubble takes the text of the bubble; the parchment chat of the Middle Ages has its own ok and danger colours that read on it', () => {
  assert.match(chat, /\.chat-screen \.mrow\.mine \.msg \.quote b,[^{]*\{\s*color:\s*var\(--bubble-out-text-chat/);
  const med = decls(skins.match(/:root\[data-skin="medieval"\] \.chat-screen \{([^}]*)\}/)[1]);
  const bgc = color(med['--bg'], med);
  const bin = over(color(med['--bubble-in'], med), bgc);
  for (const t of ['--ok', '--danger']) for (const [n, base] of [['bg', bgc], ['bubble-in', bin]]) {
    const r = ratio(color(med[t], med), base);
    assert.ok(r >= 4.5, 'medieval chat ' + t + ' on ' + n + ' ' + r.toFixed(2));
  }
});

test('the parchment chat re-points the aliases of app.css (--raised, --line, --line-soft) at its own surfaces: a button in it was dark on dark', () => {
  const med = skins.match(/:root\[data-skin="medieval"\] \.chat-screen \{([^}]*)\}/)[1];
  for (const t of ['--raised: var(--surface-2)', '--line: var(--border-strong)', '--line-soft: var(--border)']) assert.ok(med.includes(t), t);
});

test('skins.css no longer repeats those rules (they live in chat.css for every look)', () => {
  assert.doesNotMatch(skins, /\.chat-screen \.meta\b[^{]*\{[^}]*--text-sub/);
  assert.doesNotMatch(skins, /data-ink/);
});

test('the avatar: black letters where white does not read, inline; no mark for a stylesheet', () => {
  assert.doesNotMatch(avatar, /data-ink/);
  assert.match(avatar, /color:\{darkInk \? '#000' : '#fff'\}/);
  assert.doesNotMatch(avatar, /font-semibold text-white/);
});

// ---- LOOK-12b-2: the token --text-sub is held by contrast, not only by "reads": it must sit strictly between the muted text and the text,
// on every theme. That catches --faint, a bare var(--muted), and a mix that leans to --text (30 % muted). A mix of 50-80 % passes.
function crOn(v, tok, base) { return ratio(over(color(v[tok], v), base), base); }
function sub(v) {
  const bg = over(color(v['--bg'], v), [0, 0, 0]);
  const bin = over(color(v['--bubble-in'], v), bg);
  const surf = over(color(v['--surface-1'], v), bg);
  return [['bubble-in', bin], ['surface-1', surf], ['bg', bg]].map(([n, base]) => ({ n, base, sub: crOn(v, '--text-sub', base), muted: crOn(v, '--muted', base), text: crOn(v, '--text', base), faint: crOn(v, '--faint', base) }));
}

test('--text-sub is stronger than --muted and weaker than --text on every theme and the default look (not --faint, not a bare --muted, not a mix near the text)', () => {
  let lo = 9, hi = 0;
  for (const [id, v] of sets()) {
    for (const r of sub(v)) {
      const pos = (r.sub - r.muted) / (r.text - r.muted); // 0 = as muted, 1 = as text
      assert.ok(r.sub > r.muted + 0.05, `${id} on ${r.n}: --text-sub ${r.sub.toFixed(2)} is not above --muted ${r.muted.toFixed(2)} (--faint ${r.faint.toFixed(2)})`);
      assert.ok(r.sub < r.text - 0.05, `${id} on ${r.n}: --text-sub ${r.sub.toFixed(2)} is as strong as --text ${r.text.toFixed(2)}`);
      assert.ok(pos >= 0.12 && pos <= 0.6, `${id} on ${r.n}: position ${pos.toFixed(2)} between --muted and --text`);
      lo = Math.min(lo, pos); hi = Math.max(hi, pos);
    }
  }
  assert.ok(hi > lo, `positions ${lo.toFixed(2)}..${hi.toFixed(2)}`);
});

test('the formula of --text-sub is the same on :root and in the common block of the themes, and it mixes --muted and --text', () => {
  const re = /color-mix\(in srgb,\s*var\(--muted\)\s*(\d+)%,\s*var\(--text\)\)/;
  const a = rootTokens['--text-sub'].match(re);
  const b = skinCommon['--text-sub'].match(re);
  assert.ok(a && b, 'a mix of --muted and --text');
  assert.equal(a[1], b[1]);
  assert.ok(+a[1] >= 50 && +a[1] <= 80, 'muted share ' + a[1]);
});

test('the avatar picks the ink by contrast: the real rule in the component, and every colour of the palette gets the ink that reads', async () => {
  assert.match(avatar, /\$:\s*darkInk\s*=\s*ink\(hex2rgb\(tint\)\)\s*===\s*'#000';/);
  assert.match(avatar, /color:\{darkInk \? '#000' : '#fff'\}/);
  const C = await import('../src/lib/color.js');
  const store = rd('../src/lib/stores/peers.store.js');
  const palette = [...store.match(/const PALETTE = \[([^\]]*)\]/)[1].matchAll(/'(#[0-9a-f]{6})'/g)].map((m) => m[1]);
  assert.ok(palette.length >= 8);
  for (const hex of palette) {
    const bgc = color(hex, {});
    const white = ratio([255, 255, 255, 1].slice(0, 3), bgc);
    const black = ratio([0, 0, 0], bgc);
    const dark = C.ink(C.hex2rgb(hex)) === '#000';
    assert.equal(dark, black > white, `${hex}: the ink that reads best is ${black > white ? 'black' : 'white'}`);
    const got = Math.max(dark ? black : white, 0);
    assert.ok(got >= Math.min(4.5, Math.max(white, black)), `${hex}: ink ${got.toFixed(2)}`);
  }
});

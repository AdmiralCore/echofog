import { test } from 'node:test';
import assert from 'node:assert/strict';
import { color, over, ratio, decls, skinBlocks, darkBase, lightBase, rd } from './colorlab.mjs';

// LOOK-12 (final): --accent-fg-sub, the colour of the author of a quoted answer, is not --accent-fg. The tests of 12b only asked "reads
// 4.5", and a swap of the token for --accent-fg (which reads on most themes too) survived. Here the token is held by what it is:
// a mix of --accent-fg and --text, the same on :root and in the common block of the themes, used by the rule of the quote author;
// and the checker is run on the mutated sources, so that the swap is shown to turn it red.
const strip = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '');
const SRC = { app: rd('../src/app.css'), skins: rd('../src/skins.css'), chat: rd('../src/lib/features/chat/chat.css') };
const MIX = /--accent-fg-sub:\s*color-mix\(in srgb,\s*var\(--accent-fg\)\s*(\d+)%,\s*var\(--text\)\)\s*;/;

function problems(src) {
  const out = [];
  const app = strip(src.app);
  const skins = strip(src.skins);
  const chat = strip(src.chat);
  const a = app.match(MIX);
  const s = skins.match(MIX);
  if (!a) out.push(':root of app.css: --accent-fg-sub is not a mix of --accent-fg and --text');
  if (!s) out.push('common block of skins.css: --accent-fg-sub is not a mix of --accent-fg and --text');
  if (a && s && a[1] !== s[1]) out.push('the share differs: ' + a[1] + ' vs ' + s[1]);
  for (const m of [a, s]) if (m && !(+m[1] >= 40 && +m[1] <= 80)) out.push('share of --accent-fg out of 40..80: ' + m[1]);
  const rules = [...chat.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ sel: m[1].trim(), body: m[2] }));
  const quote = rules.filter((r) => /\.chat-screen \.quote b$/.test(r.sel));
  if (!quote.some((r) => /color:\s*var\(--accent-fg-sub\)/.test(r.body))) out.push('.chat-screen .quote b does not use --accent-fg-sub');
  if (quote.some((r) => /color:\s*var\(--accent-fg\)/.test(r.body))) out.push('.chat-screen .quote b uses --accent-fg');
  return out;
}

test('--accent-fg-sub: a mix of --accent-fg and --text (40-80 %), one formula in app.css and skins.css, used by the quote author', () => {
  assert.deepEqual(problems(SRC), []);
});

test('the swap --accent-fg-sub -> --accent-fg turns the check red, wherever it is made (the surviving mutation of 12b)', () => {
  const swap = (s) => s.replace(MIX, '--accent-fg-sub: var(--accent-fg);');
  assert.notDeepEqual(problems({ ...SRC, app: swap(SRC.app) }), [], 'in app.css');
  assert.notDeepEqual(problems({ ...SRC, skins: swap(SRC.skins) }), [], 'in skins.css');
  const rule = (s) => s.replace(/(\.chat-screen \.quote b\s*\{\s*color:\s*)var\(--accent-fg-sub\)/, '$1var(--accent-fg)');
  assert.notDeepEqual(problems({ ...SRC, chat: rule(SRC.chat) }), [], 'in the rule of the quote author');
  assert.notEqual(rule(SRC.chat), SRC.chat, 'the rule exists in the form the mutation expects');
  assert.notEqual(swap(SRC.app), SRC.app);
  assert.notEqual(swap(SRC.skins), SRC.skins);
});

// and it still reads on the soft tint of the accent over the incoming bubble, every theme and the default look (the 12b claim, kept)
test('the mixed token reads (4.5) on the quote tint, and differs from --accent-fg wherever --accent-fg is not already the text colour', () => {
  const skins = strip(SRC.skins);
  const blocks = skinBlocks(skins);
  const common = {};
  for (const m of skins.matchAll(/(:root\[data-skin\][^{]*)\{([^}]*)\}/g)) if (!/="/.test(m[1])) Object.assign(common, decls(m[2]));
  const sets = [['lamp', darkBase(SRC.app)], ['light base', lightBase(SRC.app)]];
  for (const id of Object.keys(blocks)) if (id !== 'blocks') sets.push([id, { ...common, ...blocks[id] }]);
  let differs = 0;
  for (const [id, v] of sets) {
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const bin = over(color(v['--bubble-in'], v), bg);
    const q = over(color(v['--accent-soft'] || 'color-mix(in srgb, ' + v['--accent'] + ' 17%, transparent)', v), bin);
    const sub = ratio(over(color(v['--accent-fg-sub'] || common['--accent-fg-sub'], v), q), q);
    assert.ok(sub >= 4.5, `${id}: ${sub.toFixed(2)}`);
    const fg = ratio(over(color(v['--accent-fg'], v), q), q);
    if (Math.abs(sub - fg) > 0.05) differs++;
  }
  assert.ok(differs >= 5, 'the token is really a different colour on most themes: ' + differs);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { color, over, ratio, skinBlocks, darkBase, lightBase, rd, decls } from './colorlab.mjs';
import * as L from '../src/lib/stores/look.js';

// LOOK-4b (acceptance of LOOK-4, findings F1-F3). The text of a bubble in a colour of one's own is chosen against the colour the bubble
// is REALLY drawn on: the colour mixed at the density over the feed background, not the opaque colour (F1). The inner texts (the lines
// of a file card, "Downloaded by…", the notes) take a softer ink that still reads (F2), and the name and the time have no opacity (F3).
const chat = rd('../src/lib/features/chat/chat.css').replace(/\/\*[\s\S]*?\*\//g, '');
const skins = rd('../src/skins.css').replace(/\/\*[\s\S]*?\*\//g, '');
const blocks = skinBlocks(skins);
const skinCommon = (() => {
  const d = {};
  for (const m of skins.matchAll(/(:root\[data-skin\][^{]*)\{([^}]*)\}/g)) if (!/="/.test(m[1])) Object.assign(d, decls(m[2]));
  return d;
})();

const COLOURS = ['#ffffff', '#000000', '#ffd400', '#808080', '#ff00ff', '#0000ff'];
const DENSITIES = [15, 30, 50, 70, 85, 100];
const D = L.LOOK_DEFAULT;
const rgb = (c) => [c[0], c[1], c[2]];
const hex2 = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
const mix = (a, b, k) => [0, 1, 2].map((i) => a[i] * k + b[i] * (1 - k));
const inkRgb = (ink) => (ink === '#000' ? [0, 0, 0] : [255, 255, 255]);

function views() {
  const out = [['lamp', darkBase(rd('../src/app.css'))], ['light base', lightBase(rd('../src/app.css'))]];
  for (const id of ['heaven', 'term', 'midnight', 'inferno', 'sakura']) if (blocks[id]) out.push([id, { ...skinCommon, ...blocks[id] }]);
  return out.map(([id, v]) => {
    const bg = rgb(over(color(v['--bg'], v), [0, 0, 0]));
    const bin = rgb(over(color(v['--bubble-in'], v), bg));
    // colorlab cannot read the percentage "var(--out-mix, 38%)" of the theme bubble: the default share is written in
    const raw = v['--bubble-out'].replace(/var\(--out-mix(?:,\s*(\d+%))?\)/g, (_, p) => p || (v['--out-mix'] || '38%'));
    const bout = rgb(over(color(raw, v), bg));
    return { id, ctx: { bg, bubbleIn: bin, bubbleOut: bout } };
  });
}
const V = views();

test('views carry the real background: the lamp, the light base and themes', () => {
  assert.ok(V.length >= 6, 'views ' + V.length);
});

test('F1: the ink of an own colour reads (4.5) on the bubble as drawn, every colour x density x view, both sides', () => {
  let n = 0;
  for (const { id, ctx } of V) for (const hex of COLOURS) for (const op of DENSITIES) {
    const v = L.lookView({ ...D, inCol: hex, outCol: hex, op }, ctx);
    const shown = mix(hex2(hex), ctx.bg, op / 100);
    for (const side of ['in', 'out']) {
      const ink = v.vars['--look-' + side + '-ink'];
      assert.ok(ink === '#000' || ink === '#fff', `${id} ${hex} ${op}% ${side}: ink ${ink}`);
      const r = ratio(inkRgb(ink), shown);
      assert.ok(r >= 4.5, `${id} ${hex} ${op}% ${side}: ${ink} on the mixed bubble ${r.toFixed(2)}`);
      n++;
    }
  }
  assert.ok(n >= 400, 'grid size ' + n);
});

test('F1: white at 15 % on a dark page takes white ink (the old choice, against the opaque colour, took black: 1.8)', () => {
  const dark = V.find((x) => x.id === 'lamp').ctx;
  const light = V.find((x) => x.id === 'light base').ctx;
  assert.equal(L.lookView({ ...D, outCol: '#ffffff', op: 15 }, dark).vars['--look-out-ink'], '#fff');
  assert.equal(L.lookView({ ...D, outCol: '#ffffff', op: 100 }, dark).vars['--look-out-ink'], '#000');
  assert.equal(L.lookView({ ...D, outCol: '#000000', op: 15 }, light).vars['--look-out-ink'], '#000');
  assert.equal(L.lookView({ ...D, outCol: '#000000', op: 100 }, light).vars['--look-out-ink'], '#fff');
});

test('F1: with no colour of one\'s own, a density below 100 chooses the ink by the theme bubble over the page', () => {
  for (const { id, ctx } of V) for (const op of [15, 50]) {
    const v = L.lookView({ ...D, op }, ctx);
    for (const [side, bub] of [['in', ctx.bubbleIn], ['out', ctx.bubbleOut]]) {
      const ink = v.vars['--look-' + side + '-ink'];
      assert.ok(ink, `${id} ${op}% ${side}: an ink is set`);
      const r = ratio(inkRgb(ink), mix(bub, ctx.bg, op / 100));
      assert.ok(r >= 4.5, `${id} ${op}% ${side}: ${r.toFixed(2)}`);
    }
  }
});

test('F1: the default look puts nothing; without a reader of the page the colour falls back to the opaque one', () => {
  assert.deepEqual(L.lookView(D), { attrs: {}, vars: {} });
  assert.deepEqual(L.lookView(D, V[0].ctx), { attrs: {}, vars: {} });
  assert.equal(L.lookView({ ...D, outCol: '#ffffff' }).vars['--look-out-ink'], '#000');
});

test('F2: the soft ink of the inner texts reads (4.5) on the bubble as drawn, and is softer than the ink in most of the grid', () => {
  let soft = 0;
  for (const { id, ctx } of V) for (const hex of COLOURS) for (const op of DENSITIES) {
    const v = L.lookView({ ...D, inCol: hex, outCol: hex, op }, ctx);
    const shown = mix(hex2(hex), ctx.bg, op / 100);
    for (const side of ['in', 'out']) {
      const sub = v.vars['--look-' + side + '-sub'];
      assert.match(sub || '', /^#[0-9a-f]{6}$/, `${id} ${hex} ${op}% ${side}: soft ink`);
      const r = ratio(hex2(sub), shown);
      assert.ok(r >= 4.5, `${id} ${hex} ${op}% ${side}: soft ink ${sub} on the bubble ${r.toFixed(2)}`);
      if (sub !== (v.vars['--look-' + side + '-ink'] === '#000' ? '#000000' : '#ffffff')) soft++;
    }
  }
  assert.ok(soft > 100, 'softer than the ink: ' + soft);
});

const rules = [...chat.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ sel: m[1].trim(), body: m[2] }));
const lookRules = rules.filter((r) => /data-look-(in|out)ink/.test(r.sel));
const takes = (side, row, part) => lookRules.some((x) => x.sel.includes('data-look-' + side + 'ink') && x.sel.includes(row) && x.sel.includes(part)
  && new RegExp('color:\\s*var\\(--look-' + side + '-sub\\)').test(x.body));

test('F2: under an own ink the inner texts (.sub, .note, .edited) take the soft ink of that side', () => {
  for (const [side, row] of [['in', ':not(.mine)'], ['out', '.mine']]) for (const part of ['.sub', '.note', '.edited']) {
    assert.ok(takes(side, row, part), `${side} ${part}`);
  }
});

test('F3: name and time inside a bubble in an own colour have no opacity; they take the soft ink', () => {
  assert.ok(!lookRules.some((r) => /opacity/.test(r.body)), 'no opacity in the own-ink rules');
  assert.doesNotMatch(chat, /data-look-(in|out)col[^{]*\{[^}]*opacity/);
  assert.ok(takes('in', ':not(.mine)', '.sender'), 'in .sender');
  assert.ok(takes('in', ':not(.mine)', '.meta'), 'in .meta');
  assert.ok(takes('out', '.mine', '.meta'), 'out .meta');
});

test('the rules key on the ink attribute, set with the colour or a density below 100', () => {
  const ctx = V[0].ctx;
  assert.equal(L.lookView({ ...D, outCol: '#ffd400' }, ctx).attrs['data-look-outink'], '');
  assert.equal(L.lookView({ ...D, op: 40 }, ctx).attrs['data-look-inink'], '');
  assert.equal(L.lookView({ ...D, op: 40 }, ctx).attrs['data-look-outink'], '');
  assert.equal(L.lookView({ ...D, inCol: '#ffd400' }, ctx).attrs['data-look-outink'], undefined);
  assert.match(chat, /html\[data-look-outink\]/);
  assert.match(chat, /html\[data-look-inink\]/);
  assert.equal(L.lookView({ ...D, op: 60 }, ctx).vars['--look-op'], '60%');
  assert.equal(typeof L.readPageColours, 'function');
  assert.equal(typeof L.refreshLook, 'function');
});

// ---- LOOK-4c: the widgets inside a bubble that carry a tint of their own (the note of a file card, the quote, the reaction chips) hid the
// measured ink on a second layer (warn / accent tint): under an own ink they are drawn without that tint, so what was measured is what reads.
test('4c: under an own ink the note, the quote and the reaction chips have no tint of their own, and their texts take the ink', () => {
  for (const [side, row] of [['in', ':not(.mine)'], ['out', '.mine']]) {
    const mine = lookRules.filter((x) => x.sel.includes('data-look-' + side + 'ink') && x.sel.includes(row));
    const sels = (x) => x.sel.split(',').map((s) => s.trim());
    // the end of a selector, whole class names only: ".rx" is not ".rxx", ".note" is not ".notex" (4d)
    const ends = (s, tail) => { const a = s.split(/\s+/); const t = tail.split(' '); return a.length >= t.length && t.every((p, i) => a[a.length - t.length + i] === p); };
    const rule = (tail, test) => mine.some((x) => test(x) && sels(x).some((s) => ends(s, tail)));
    const bare = (x) => /background:\s*transparent/.test(x.body);
    const col = (k) => (x) => x.body.replace(/\s+/g, ' ').includes('color: var(--look-' + side + '-' + k + ')');
    assert.ok(ends('a .rx', 'a .rx') && !ends('a .rxx', 'a .rx') && !ends('a .notex', '.note'), 'the matcher takes whole classes');
    for (const part of ['.note', '.quote:not(:hover)', '.rx']) assert.ok(rule(part, bare), `${side} ${part}: no tint`);
    assert.ok(rule('.rx', col('sub')), `${side} .rx text`);
    assert.ok(rule('.rx span', col('sub')), `${side} .rx span`);
    assert.ok(rule('.rx.on span', col('ink')), `${side} .rx.on span`);
    // 4d: the "N comments" button of a message
    assert.ok(rule('.replies', col('sub')), `${side} .replies`);
  }
});

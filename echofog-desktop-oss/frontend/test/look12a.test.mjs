import { test } from 'node:test';
import assert from 'node:assert/strict';
import { color, over, ratio, decls, skinBlocks, rd } from './colorlab.mjs';

// LOOK-12a: the secondary text of a chat (time, "edited", a deleted message, the note of a failed send, the lines of a file card, the
// letters of an avatar) reads in every theme. The tokens come from the common block of skins.css; the default look (no theme) is not
// touched: every rule is under :root[data-skin].
const css = rd('../src/skins.css').replace(/\/\*[\s\S]*?\*\//g, '');
const blocks = skinBlocks(css);
const common = (() => {
  const d = {};
  for (const m of css.matchAll(/(:root\[data-skin\][^{]*)\{([^}]*)\}/g)) if (!/="/.test(m[1])) Object.assign(d, decls(m[2]));
  return d;
})();

test('the common block has the secondary-text token', () => {
  assert.ok(common['--text-sub'], '--text-sub');
});

test('secondary text reads (4.5) on the panel, the page and the incoming bubble in every theme; on the own bubble the text of the bubble is used', () => {
  assert.ok(Object.keys(blocks).length >= 27);
  for (const id of Object.keys(blocks)) {
    if (id === 'blocks') continue; // the sky is in its --bg and its panels come with LOOK-11 (as in look1.test.mjs)
    const v = { ...common, ...blocks[id] };
    const bg = over(color(v['--bg'], v), [0, 0, 0]);
    const surf = over(color(v['--surface-1'], v), bg);
    const bin = over(color(v['--bubble-in'], v), bg);
    const sub = color(v['--text-sub'], v);
    for (const [name, base] of [['bg', bg], ['surface-1', surf], ['bubble-in', bin]]) {
      const r = ratio(over(sub, base), base);
      assert.ok(r >= 4.5, `${id}: --text-sub on ${name} ${r.toFixed(2)}`);
    }
    // the own bubble: its text is the token look2.test.mjs already holds at 4.5 for every theme and any accent
  }
});

// the rules of the chat and the letters of the avatar moved to chat.css / Avatar.svelte in LOOK-12b (test/look12b.test.mjs)

test('the default look is not touched: no new rule outside :root[data-skin]', () => {
  const body = css.replace(/@keyframes[^{]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}/g, '');
  for (const m of body.matchAll(/([^{}]+)\{[^{}]*\}/g)) for (const s of m[1].split(',')) assert.match(s.trim(), /^(:root\[data-(skin|accent)|html\[data-skin)/, s.trim());
});

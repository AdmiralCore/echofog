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
const avatar = rd('../src/lib/components/ui/Avatar.svelte');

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

test('the rules: time, edited, deleted, failed-send note and file-card lines use the tokens, own bubble gets the text of the bubble; all under :root[data-skin]', () => {
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ sel: m[1].trim(), body: m[2] }));
  const find = (re) => rules.filter((r) => re.test(r.sel));
  for (const part of ['.meta', '.gone-text', '.fail-note.pend']) {
    const r = find(new RegExp(part.replace(/\./g, '\\.') + '(?![\\w-])')).filter((x) => !/\.mine/.test(x.sel));
    assert.ok(r.length, part);
    for (const x of r) { assert.match(x.sel, /^:root\[data-skin\]/, x.sel); assert.match(x.body, /color:\s*var\(--text-sub\)/, x.sel); }
  }
  for (const part of ['.meta', '.edited', '.sub', '.note']) {
    const r = find(new RegExp('\\.mrow\\.mine[^,]*' + part.replace(/\./g, '\\.') + '(?![\\w-])'));
    assert.ok(r.length, 'own bubble ' + part);
    for (const x of r) { assert.match(x.sel, /^:root\[data-skin\]/, x.sel); assert.match(x.body, /color:\s*var\(--bubble-out-text-chat,\s*var\(--bubble-out-text\)\)/, x.sel); }
  }
  for (const part of ['.sub', '.note']) assert.ok(find(new RegExp('\\.msg[^,]*' + part.replace(/\./g, '\\.') + '(?![\\w-])')).filter((x) => !/\.mine/.test(x.sel)).length, 'in a bubble ' + part);
});

test('the letters of an avatar: dark ink where white does not read (a mark on the element, the colour only under a theme)', () => {
  assert.match(avatar, /data-ink=\{/);
  assert.match(avatar, /import \{[^}]*\bink\b[^}]*\} from '\.\.\/\.\.\/color\.js'/);
  assert.match(css, /:root\[data-skin\] \[data-ink="dark"\]\s*\{\s*color:\s*#000/);
  assert.doesNotMatch(avatar, /style="[^"]*color:\s*#000/, 'no inline colour: the default look keeps its white');
});

test('the default look is not touched: no new rule outside :root[data-skin]', () => {
  const body = css.replace(/@keyframes[^{]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}/g, '');
  for (const m of body.matchAll(/([^{}]+)\{[^{}]*\}/g)) for (const s of m[1].split(',')) assert.match(s.trim(), /^(:root\[data-(skin|accent)|html\[data-skin)/, s.trim());
});

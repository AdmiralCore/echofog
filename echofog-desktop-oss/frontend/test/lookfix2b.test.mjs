import { test } from 'node:test';
import assert from 'node:assert/strict';
import { rd } from './colorlab.mjs';
import { chatsLayout, initialChatsWidth, MIN_CHAT, LIST_MIN, LIST_MAX, LIST_DEFAULT } from '../src/lib/layout/chats.js';

// LOOK-FIX-2b: the layout of the list and the chat in one pure function. (1) the first width comes from the window, not a fixed 1000;
// (2) the narrow view depends on the width of the list; (3) a saved width of the list that does not fit is shown narrower (never
// written back), the chat keeps at least MIN_CHAT, and when even that does not fit the view is narrow.
test('constants: the chat keeps 380, the list is 250..460, 320 by default', () => {
  assert.deepEqual([MIN_CHAT, LIST_MIN, LIST_MAX, LIST_DEFAULT], [380, 250, 460, 320]);
});

test('2: the default list (320) goes narrow under 700 as before; a narrower list lets the window go narrower', () => {
  assert.equal(chatsLayout(700, 320).narrow, false);
  assert.equal(chatsLayout(699, 320).narrow, true);
  assert.equal(chatsLayout(640, 250).narrow, false, '250 + 380 = 630');
  assert.equal(chatsLayout(629, 250).narrow, true);
});

test('3: a saved width that does not fit is shown shrunk so that the chat keeps 380; never over the saved width, never under the floor', () => {
  assert.deepEqual(chatsLayout(1000, 460), { narrow: false, list: 460 }, 'room enough: as saved');
  assert.deepEqual(chatsLayout(840, 460), { narrow: false, list: 460 });
  const a = chatsLayout(760, 460);
  assert.equal(a.narrow, false);
  assert.equal(a.list, 380, 'the chat gets 380 of 760');
  const b = chatsLayout(700, 460);
  assert.deepEqual(b, { narrow: false, list: 320 }, 'at 700 the list is 320, the old threshold');
  for (let w = 700; w <= 1400; w += 7) for (const s of [250, 300, 320, 400, 460]) {
    const l = chatsLayout(w, s);
    if (l.narrow) continue;
    assert.ok(l.list <= s, `${w}/${s}: not wider than saved`);
    assert.ok(w - l.list >= MIN_CHAT, `${w}/${s}: the chat keeps ${MIN_CHAT}`);
    assert.ok(l.list >= Math.min(s, LIST_DEFAULT), `${w}/${s}: not under the floor`);
  }
});

test('3: when it does not fit even at the floor the view is narrow; the saved value is clamped to 250..460 and junk is the default', () => {
  assert.equal(chatsLayout(600, 460).narrow, true);
  assert.equal(chatsLayout(1000, 9999).list, 460);
  assert.equal(chatsLayout(1000, 10).list, 250);
  for (const bad of [NaN, undefined, null, 'x', 0, -5]) assert.equal(chatsLayout(1000, bad).list, 320, String(bad));
  assert.equal(chatsLayout(NaN, 320).narrow, false, 'an unknown width is not narrow (no flash)');
});

test('1: the first width comes from the window: narrow from the first paint', () => {
  assert.equal(initialChatsWidth(1280), 1280 - 56, 'the rail takes 56');
  assert.equal(initialChatsWidth(600), 600, 'under 640 there is a bottom bar, no rail');
  assert.equal(chatsLayout(initialChatsWidth(740), 320).narrow, true, 'a 740 window: the chats area is 684, narrow at once');
  assert.equal(chatsLayout(initialChatsWidth(1200), 320).narrow, false);
  for (const bad of [NaN, undefined, 0, -1, Infinity]) assert.equal(initialChatsWidth(bad), 1000, String(bad));
});

test('Chats.svelte uses the layout function: no fixed 1000, no fixed 700, the stored width is not rewritten by the shrink', () => {
  const src = rd('../src/lib/views/Chats.svelte');
  assert.match(src, /chatsLayout\(/);
  assert.match(src, /\$: narrow = layout\.narrow;/, 'narrow comes from the layout, not a constant');
  assert.match(src, /\$: layout = chatsLayout\(width, listWidth\);/);
  assert.match(src, /initialChatsWidth\(/);
  assert.doesNotMatch(src, /let width = 1000/);
  assert.doesNotMatch(src, /width < 700/);
  assert.match(src, /width:\$\{layout\.list\}px/);
  // the value saved by a drag is the one dragged to, not the shrunk one shown
  assert.match(src, /localStorage\.setItem\('echofog\.chatsWidth', String\(listWidth\)\)/);
});

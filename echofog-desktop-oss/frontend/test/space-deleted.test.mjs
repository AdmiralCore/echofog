import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (rel) => readFileSync(new URL('../' + rel, import.meta.url), 'utf8');
const store = src('src/lib/stores/chats.js');
const chatsView = src('src/lib/views/Chats.svelte');

// SPACE-DELETED-1: a space its owner deleted is an archive; the chat list carries the mark from the
// core, and the window takes such a space off the list (the open one stays, so it does not vanish
// under the person reading it).

test('the chat row carries the closed mark of the core', () => {
  assert.match(store, /closed: !!d\.closed/, 'rowOf reads the flag of ConversationDTO');
});

test('the list leaves out a deleted space, but not the one that is open', () => {
  const at = chatsView.indexOf('$: sorted = [...$chats]');
  assert.ok(at >= 0, 'the sorted list is in the view');
  const decl = chatsView.slice(at, chatsView.indexOf('.sort(', at));
  assert.match(decl, /\.filter\(\(c\) => !c\.closed \|\| c\.id === \$activeId\)/, 'a closed row is filtered out unless it is open');
});

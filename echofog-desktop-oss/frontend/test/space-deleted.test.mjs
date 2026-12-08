import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (rel) => readFileSync(new URL('../' + rel, import.meta.url), 'utf8');
const store = chatsSource();
const chatsView = src('src/lib/views/Chats.svelte');
const rail = src('src/lib/features/chat/SpacesRail.svelte');
const shell = src('src/lib/views/Shell.svelte');

// SPACE-DELETED-1: a space its owner deleted is an archive; the chat row carries the mark from the
// core, and the windows take such a space off their lists (the open one stays, so it does not vanish
// under the person reading it). One selector serves the chat list, the rail of spaces and the unread
// count, so they cannot disagree (SPACE-DELETED-1 return 1).

test('the chat row carries the closed mark of the core', () => {
  assert.match(store, /closed: !!d\.closed/, 'rowOf reads the flag of ConversationDTO');
});

test('one shared selector leaves out a deleted space, but not the one that is open', () => {
  assert.match(
    store,
    /export const listedChats = derived\(\[chats, activeId\], \(\[\$chats, \$activeId\]\) => \$chats\.filter\(\(c\) => !c\.closed \|\| c\.id === \$activeId\)\);/,
    'the selector is defined once, in the store',
  );
  assert.match(store, /import \{ writable, get, derived \} from 'svelte\/store';/, 'derived is imported');
});

// the chat switcher of a space (ChannelBar) lists the chats too: a deleted space must not be there either
test('the chat switcher reads the shared selector', () => {
  const bar = readFileSync(new URL('../src/lib/features/chat/ChannelBar.svelte', import.meta.url), 'utf8');
  assert.match(bar, /import \{ [^}]*\blistedChats\b[^}]*\} from '\.\.\/\.\.\/stores\/chats\.js';/, 'ChannelBar imports listedChats');
  assert.match(bar, /\$: sortedChats = \[\.\.\.\$listedChats\]\.sort\(/, 'the switcher sorts the listed chats');
  assert.doesNotMatch(bar, /\$: sortedChats = \[\.\.\.\$chats\]/, 'the switcher does not read all chats');
});

test('the chat list reads the shared selector', () => {
  const at = chatsView.indexOf('$: sorted = [...$listedChats]');
  assert.ok(at >= 0, 'the sorted list reads listedChats');
  assert.doesNotMatch(chatsView, /!c\.closed \|\| c\.id === \$activeId/, 'the view does not carry its own copy of the rule');
});

test('the rail of spaces leaves a deleted space out, the way the list does', () => {
  assert.match(rail, /\$listedChats/, 'the rail imports the shared selector');
  assert.match(rail, /\$: spaces = \[\.\.\.\$listedChats\.filter\(\(c\) => c\.kind === 'group'\)\]/, 'the spaces come from it');
  assert.doesNotMatch(rail, /\$: spaces = \[\.\.\.\$chats\./, 'the rail does not build its list from all chats');
});

test('the unread count of the shell does not count a hidden space', () => {
  assert.match(shell, /\$: unread = \$listedChats\.reduce\(/, 'the badge sums the listed chats only');
});

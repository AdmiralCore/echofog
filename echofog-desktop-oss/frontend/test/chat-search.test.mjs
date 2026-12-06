import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// CHAT-SEARCH-1: the window asks the core for the text of the log; it does not look only at what is loaded.
const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the pieces of a snippet: what is marked is told from what is not', async () => {
  const { snippetParts } = await import('../src/lib/searchhit.js');
  assert.deepEqual(snippetParts('Привет, мир', [[0, 6]]), [{ text: 'Привет', hit: true }, { text: ', мир', hit: false }]);
  assert.deepEqual(snippetParts('мир и привет', [[0, 3], [6, 12]]), [{ text: 'мир', hit: true }, { text: ' и ', hit: false }, { text: 'привет', hit: true }]);
  assert.deepEqual(snippetParts('просто', []), [{ text: 'просто', hit: false }]);
  assert.deepEqual(snippetParts('', []), []);
  // characters, not bytes: a mark after an emoji lands on the right letters
  assert.deepEqual(snippetParts('😀 мир', [[2, 5]]), [{ text: '😀 ', hit: false }, { text: 'мир', hit: true }]);
});

test('a hit names the chat the way the list does, and the channel to open', async () => {
  const { hitTarget } = await import('../src/lib/searchhit.js');
  assert.deepEqual(hitTarget({ ref: { kind: 'dm', id: 'ab' } }), { chatId: 'd:ab', channel: '' });
  assert.deepEqual(hitTarget({ ref: { kind: 'group', id: 'g1', channel: 'c2' } }), { chatId: 'g:g1', channel: 'c2' });
});

test('a query with no word in it asks nothing', async () => {
  const { searchWanted } = await import('../src/lib/searchhit.js');
  assert.equal(searchWanted(''), false);
  assert.equal(searchWanted('  ,. '), false);
  assert.equal(searchWanted('м'), true);
  assert.equal(searchWanted(' привет '), true);
});

test('the find bar of a chat asks the core, and a match far back is loaded before it is shown', () => {
  const conv = src('views/Conversation.svelte');
  assert.match(conv, /searchChats\(/, 'the matches come from the core');
  assert.match(conv, /list\?\.goTo\(/, 'a match that is not loaded yet is paged to');
  assert.doesNotMatch(conv, /\$messages\.filter\(\(m\) => !m\.system && haystack\(m\)/, 'no longer only the loaded messages');
});

test('the list of chats searches every chat through the core and opens a hit at its message', () => {
  const chats = src('views/Chats.svelte');
  assert.match(chats, /SearchHits/, 'the list shows the hits');
  const hits = src('features/chat/SearchHits.svelte');
  assert.match(hits, /searchChats\(null/, 'one search over every chat');
  assert.match(hits, /jumpTo\.set\(/, 'a hit opens the chat at the message');
  assert.match(hits, /openChannel\(/, 'and its channel');
});

test('the jump to a message that is far back loads the pages before it', () => {
  const list = src('features/chat/MessageList.svelte');
  assert.match(list, /else \{[^}]*goTo\(j\.msgId\)/s);
});

test('the query is kept only in the field: never in a store that is saved', () => {
  const s = src('stores/search.js');
  assert.doesNotMatch(s, /localStorage|sessionStorage/);
});

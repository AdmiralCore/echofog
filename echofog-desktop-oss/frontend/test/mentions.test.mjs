import { chatsSource } from './source.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { EVERYBODY, MAX_MENTIONS, canPick, collect, findQuery, highlight, insert, keyAction, matches, peopleOf } from '../src/lib/mentions.js';

const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const id = (c) => c.repeat(64);
const short = (s) => s.slice(0, 4) + '…';
const people = [
  { id: id('a'), show: 'Анна', label: 'Анна' },
  { id: id('b'), show: 'Борис', label: 'Борис' },
  { id: id('c'), show: 'Анна Петрова', label: 'Анна Петрова' },
];

test('"@" and letters before the cursor ask for the list', () => {
  assert.deepEqual(findQuery('@', 1), { start: 0, query: '' });
  assert.deepEqual(findQuery('привет @Ан', 10), { start: 7, query: 'Ан' });
  assert.deepEqual(findQuery('(@bo) x', 4), { start: 1, query: 'bo' });
  assert.equal(findQuery('mail@example.org', 16), null, 'an address is no mention');
  assert.equal(findQuery('@Анна и', 7), null, 'a space ends it');
  assert.equal(findQuery('привет', 6), null);
});

test('the list: the members without me, the name in the space or else the short ID, my own name for them only shown', () => {
  const list = peopleOf(
    [{ peerId: id('a'), name: 'Анна' }, { peerId: id('b') }, { peerId: id('d'), name: 'Я', isMe: true }, { peerId: id('e'), name: 'Анна' }],
    (p) => (p === id('b') ? 'Сосед' : short(p)),
    short,
  );
  assert.deepEqual(list.map((p) => p.id), [id('a'), id('b'), id('e')]);
  assert.equal(list[1].show, 'Сосед');
  assert.equal(list[1].label, short(id('b')), 'the name only I gave is not written into the message');
  assert.notEqual(list[0].label, list[2].label, 'two of one name are told apart');
});

test('the list is filtered by the letters and never longer than 8 rows', () => {
  assert.deepEqual(matches(people, 'анн').map((p) => p.show), ['Анна', 'Анна Петрова']);
  assert.deepEqual(matches(people, 'петр').map((p) => p.show), ['Анна Петрова']);
  assert.deepEqual(matches(people, 'zz'), []);
  const many = Array.from({ length: 60 }, (_, i) => ({ id: String(i), show: 'p' + i, label: 'p' + i }));
  assert.equal(matches(many, '').length, 8);
  assert.deepEqual(matches(many, 'p59').map((p) => p.show), ['p59']);
});

test('"@all" is offered only with the right', () => {
  assert.ok(!matches(people, '').some((p) => p.id === EVERYBODY));
  assert.equal(matches(people, '', { all: true })[0].id, EVERYBODY);
  assert.equal(matches(people, 'al', { all: true })[0].label, 'all');
  assert.ok(!matches(people, 'бор', { all: true }).some((p) => p.id === EVERYBODY));
});

test('a pick writes "@label " in place of what was typed, and the node ID goes beside the text', () => {
  const r = insert('привет @Ан, как дела', { start: 7, query: 'Ан' }, 10, 'Анна');
  assert.deepEqual(r, { text: 'привет @Анна , как дела', caret: 13 });
  const picked = new Map([['Анна', id('a')], ['Анна Петрова', id('c')], ['all', EVERYBODY]]);
  assert.deepEqual(collect('@Анна и @Анна, привет', picked), { mentions: [id('a')], mentionAll: false });
  assert.deepEqual(collect('@Анна Петрова!', picked), { mentions: [id('c')], mentionAll: false }, 'the longer name is not taken for the shorter');
  assert.deepEqual(collect('@all сбор', picked), { mentions: [], mentionAll: true });
  assert.deepEqual(collect('@Аннабель, mail@all', picked), { mentions: [], mentionAll: false }, 'a rubbed out mention names nobody');
});

test('one message names at most 50', () => {
  assert.equal(MAX_MENTIONS, 50);
  const picked = new Map(Array.from({ length: 50 }, (_, i) => ['p' + i, 'id' + i]));
  const text = [...picked.keys()].map((l) => '@' + l).join(' ');
  assert.equal(canPick(text, picked, 'new'), false);
  assert.equal(canPick(text, picked, 'id3'), true, 'one named already');
  assert.equal(canPick(text, picked, EVERYBODY), true);
  assert.equal(canPick('@p1', picked, 'new'), true);
});

test('arrows move, Enter and Tab pick, Esc closes; a closed list takes no key', () => {
  assert.deepEqual(keyAction('ArrowDown', 0, 3), { type: 'move', index: 1 });
  assert.deepEqual(keyAction('ArrowDown', 2, 3), { type: 'move', index: 0 });
  assert.deepEqual(keyAction('ArrowUp', 0, 3), { type: 'move', index: 2 });
  assert.deepEqual(keyAction('Enter', 1, 3), { type: 'pick' });
  assert.deepEqual(keyAction('Tab', 1, 3), { type: 'pick' });
  assert.deepEqual(keyAction('Escape', 1, 3), { type: 'close' });
  assert.equal(keyAction('Enter', 0, 0), null);
  assert.equal(keyAction('a', 0, 3), null);
});

test('a message with mentions has them set off; one without keeps its text whole', () => {
  const parts = [{ text: 'привет @Анна Петрова и @кто-то, mail@example.org' }, { text: 'https://e.example.org/@x', href: 'https://e.example.org/@x' }];
  const out = highlight(parts, { mentions: [id('c')] }, ['Анна Петрова', 'Анна']);
  assert.deepEqual(out.filter((p) => p.mention).map((p) => p.text), ['@Анна Петрова', '@кто-то']);
  assert.equal(out.map((p) => p.text).join(''), parts.map((p) => p.text).join(''));
  assert.deepEqual(highlight(parts, { mentions: [] }, ['Анна']), parts);
  assert.deepEqual(highlight([{ text: '@all' }], { mentionsAll: true }, []).map((p) => !!p.mention), [true]);
});

test('the window carries the mentions from the field to the core and sets them off', () => {
  const composer = read('features/chat/Composer.svelte');
  assert.match(composer, /keyAction\(e\.key, /, 'the list takes the keys first');
  assert.match(composer, /role="listbox"/);
  assert.match(composer, /collect\(next\.text, /, 'what is sent names whom the text still names');
  assert.match(chatsSource(), /App\.ChatSend\(openRef\(conv\), \{ text, replyTo, thread: threadRoot, metadata, mentions, mentionAll \}\)/);
  assert.match(read('views/Conversation.svelte'), /send\(outgoing, \{[^}]*mentions, mentionAll[^}]*\}\)/);
  assert.match(read('features/chat/ThreadPanel.svelte'), /send\(outgoing, \{[^}]*mentions, mentionAll[^}]*\}\)/);
  assert.match(read('features/chat/MessageBubble.svelte'), /highlight\(linkify\(shownText\), m, /);
  assert.match(read('features/chat/ThreadPanel.svelte'), /highlight\(linkify\(c\.text\), c, /);
});

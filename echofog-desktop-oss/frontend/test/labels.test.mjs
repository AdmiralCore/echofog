// 1082: the labels the core writes itself (an unnamed contact, an album without a caption) are said by the window.
import { chatsSource } from './source.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { contactName, albumLabel } from '../src/lib/labels.js';
import chats from '../src/lib/i18n/ns/chats.js';

const say = (lang) => (key, p = {}) => (chats[lang][key] ?? key).replace(/\{(\w+)\}/g, (all, n) => p[n] ?? all);
const read = (p) => readFileSync(new URL('../' + p, import.meta.url), 'utf8');
const fids = ['a'.repeat(32), 'b'.repeat(32), 'c'.repeat(32)];
const album = { meta: JSON.stringify({ album: { fids, nocap: true } }), text: 'Альбом: 3' };

test('the words match what the core writes', () => {
  assert.match(read('../../echofog-core-oss/internal/v2/app/contacts.go'), /"Контакт " \+ node\[:6\]/);
  assert.match(read('../../echofog-core-oss/internal/v2/app/album.go'), /"Альбом: %d"/);
  assert.equal(say('ru')('chats.defaultContact', { id: '1a2b3c' }), 'Контакт 1a2b3c');
  assert.equal(say('ru')('chats.album.title', { n: 3 }), 'Альбом: 3');
});

test('an unnamed contact is said in the language of the window; a name of a person stays', () => {
  assert.equal(contactName('Контакт 1a2b3c', say('en')), 'Contact 1a2b3c');
  assert.equal(contactName('Контакт 1a2b3c', say('ru')), 'Контакт 1a2b3c');
  for (const own of ['Анна', 'Контакт Марина', 'Контакт 1a2b3c мамы', 'Bob']) assert.equal(contactName(own, say('en')), own);
  assert.equal(contactName('', say('en')), '');
  assert.equal(contactName(undefined, say('en')), '');
});

test('an album without a caption is said by its code, not by the stored text', () => {
  assert.equal(albumLabel(album, say('en')), 'Album: 3');
  assert.equal(albumLabel({ ...album, edited: true }, say('en')), '');
  assert.equal(albumLabel({ ...album, deleted: true }, say('en')), '');
  assert.equal(albumLabel({ meta: JSON.stringify({ album: { fids } }), text: 'a caption' }, say('en')), '');
  assert.equal(albumLabel({ text: 'Альбом: 3' }, say('en')), '');
});

test('every screen that shows such a name says it by these words', () => {
  const chatsStore = chatsSource();
  assert.match(chatsStore, /albumLabel\(m, tr\) \|\|/);
  assert.match(chatsStore, /contactName\(d\.name, tr\)/);
  // a switch of the language says the labels already on the screen again
  assert.match(chatsStore, /lang\.subscribe\(/);
  for (const f of ['stores/peers.store.js', 'stores/call.store.js', 'views/Proxy.svelte',
    'components/AccessCard.svelte', 'components/ExitAccessCard.svelte', 'components/PeerList.svelte', 'components/PrivacyCard.svelte']) {
    assert.match(read('src/lib/' + f), /contactName\(/, f);
  }
});

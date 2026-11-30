import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { readContactBox } from '../src/lib/links.js';
import { makeContactLink } from '../src/lib/contact.js';
import chats from '../src/lib/i18n/ns/chats.js';

const CARD = 'AbCd'.repeat(80);
const V2 = `echofog://join?v=2&card=${CARD}`;
const KEY = 'ab'.repeat(32);

test('protocol 1: the contact box takes a contact link or a key, as before', () => {
  assert.deepEqual(readContactBox(KEY.toUpperCase(), false), { key: KEY, name: '' });
  assert.deepEqual(readContactBox(makeContactLink('Anya', KEY), false), { key: KEY, name: 'Anya' });
  assert.deepEqual(readContactBox(V2, false), { error: 'chats.err.notContact' });
});

test('protocol 2: the contact box takes an EchoFog link and keeps the case of its card', () => {
  assert.deepEqual(readContactBox(`  ${V2}  `, true), { key: V2, name: '' });
  assert.deepEqual(readContactBox(`https://h.example/join/#join?v=2&card=${CARD}`, true), { key: V2, name: '' });
  assert.deepEqual(readContactBox(`Add me: ${V2}.`, true), { key: V2, name: '' });
});

test('protocol 2: a bare key or a v1 contact link asks for an EchoFog link', () => {
  assert.deepEqual(readContactBox(KEY, true), { error: 'chats.err.keyNeedsLink' });
  assert.deepEqual(readContactBox(makeContactLink('Anya', KEY), true), { error: 'chats.err.keyNeedsLink' });
});

test('protocol 2: other text is not a link', () => {
  assert.deepEqual(readContactBox('hello', true), { error: 'chats.err.needLink' });
  assert.deepEqual(readContactBox('', true), { error: 'chats.err.needLink' });
});

test('the new texts of the contact box exist in both languages', () => {
  for (const k of ['chats.err.keyNeedsLink', 'chats.err.needLink', 'chats.pasteContactLink']) {
    assert.ok(chats.en[k], `en ${k}`);
    assert.ok(/[а-яё]/i.test(chats.ru[k] || ''), `ru ${k}`);
  }
});

test('the new contact window reads the box by the protocol of the core', () => {
  const src = readFileSync(new URL('../src/lib/views/Chats.svelte', import.meta.url), 'utf8');
  assert.match(src, /readContactBox\(contactInput, \$isV2\)/);
  assert.doesNotMatch(src, /parseContactInput\(contactInput\)\)/, 'the scan and the picture file use the same reader');
  assert.match(src, /\$isV2 \? 'chats\.pasteContactLink' : 'chats\.pasteContact'/);
});

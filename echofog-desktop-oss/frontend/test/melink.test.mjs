import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { meLinkOf, linkErrorKey, LINK_RETRY_MS } from '../src/lib/mecontact.js';
import { readContactBox, classifyLink } from '../src/lib/links.js';
import { makeContactLink } from '../src/lib/contact.js';
import chats from '../src/lib/i18n/ns/chats.js';

// ME-LINK-UI-1: the "Me" screen shows and copies the permanent join link of protocol 2 (echofog://join?v=2),
// asks again every few seconds while the core has no link, and makes a new one on request.
const KEY = 'ab'.repeat(32);
const JOIN = 'echofog://join?v=2&card=' + 'A'.repeat(300);
const chatsView = readFileSync(new URL('../src/lib/views/Chats.svelte', import.meta.url), 'utf8');
const appGo = readFileSync(fileURLToPath(new URL('../../app.go', import.meta.url)), 'utf8');

test('protocol 2 shows the join link the core gives, not a fogcontact1 link', () => {
  const v2Link = { link: JOIN, webLink: '', expiresAt: 0 };
  assert.equal(meLinkOf({ v2: true, pubKey: KEY, name: 'Ann', v2Link }), JOIN);
  assert.equal(classifyLink(meLinkOf({ v2: true, pubKey: KEY, name: 'Ann', v2Link }))?.kind, 'join');
});

test('protocol 2 with no link yet shows nothing; protocol 1 keeps its contact link', () => {
  assert.equal(meLinkOf({ v2: true, pubKey: KEY, name: 'Ann', v2Link: null }), '');
  assert.equal(meLinkOf({ v2: false, pubKey: KEY, name: 'Ann' }), makeContactLink('Ann', KEY));
  assert.equal(meLinkOf({ v2: false, pubKey: '', name: 'Ann' }), '');
});

test('while the core has no link the screen asks again after a few seconds', () => {
  assert.ok(LINK_RETRY_MS >= 3000 && LINK_RETRY_MS <= 10000, `retry ${LINK_RETRY_MS} ms`);
});

test('the core’s "link appears later" is a waiting note, and the "not built" text never reaches the person', () => {
  assert.equal(linkErrorKey('Ссылка появится после подключения к входному узлу'), 'chats.linkWaiting');
  assert.equal(linkErrorKey('v2 ещё не собран'), 'chats.linkFailed');
  assert.equal(linkErrorKey('Эту постоянную ссылку отозвать нельзя'), '', 'other core texts pass through');
});

test('a join link pasted into "Add a contact" opens the contact', () => {
  const box = readContactBox(JOIN, true);
  assert.equal(box.key, JOIN);
  assert.equal(box.error, undefined);
});

test('the screen reads the join link from the core, asks again, and can make a new one', () => {
  assert.match(chatsView, /App\.GetContactLink\(\)/, 'the link comes from the core');
  assert.match(chatsView, /App\.RevokeContactLink\(\)/, 'a new link revokes the old one');
  assert.match(chatsView, /LINK_RETRY_MS/, 'the screen asks again');
  assert.match(chatsView, /\$t\('chats\.linkNewAsk'\)/, 'the new link asks first');
  assert.doesNotMatch(chatsView, /\$: myLink = .*makeContactLink\(currentDisplayName/, 'no fogcontact1 for protocol 2');
});

test('the desktop app exposes the two contact-link methods to the window', () => {
  assert.match(appGo, /func \(a \*App\) GetContactLink\(\) \(api\.ContactLinkView, error\)/);
  assert.match(appGo, /func \(a \*App\) RevokeContactLink\(\) error/);
});

test('the new texts are in Russian and English, in a neutral form', () => {
  const keys = ['chats.linkWaiting', 'chats.linkFailed', 'chats.linkNew', 'chats.linkNewAsk', 'chats.linkNewYes', 'chats.linkNewNo'];
  for (const k of keys) {
    assert.ok(chats.en[k], `en ${k}`);
    assert.ok(chats.ru[k], `ru ${k}`);
    assert.match(chats.ru[k], /[А-Яа-яЁё]/, k);
    assert.doesNotMatch(chats.ru[k], /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*|сделал[а-я]*|нажал[а-я]*)([^А-Яа-яЁё]|$)/, k);
    assert.doesNotMatch(chats.ru[k], /собран/, `${k} does not say "not built"`);
  }
  assert.equal(chats.ru['chats.linkWaiting'], 'Ссылка появится после подключения к узлу входа');
  assert.equal(chats.en['chats.linkWaiting'], 'The link appears after the connection to an entry node');
});

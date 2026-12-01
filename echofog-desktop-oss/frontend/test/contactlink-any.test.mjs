import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { meLinkOf } from '../src/lib/mecontact.js';
import { classifyLink, linkCard, readContactBox } from '../src/lib/links.js';
import { makeContactLink } from '../src/lib/contact.js';
import chats from '../src/lib/i18n/ns/chats.js';
import settings from '../src/lib/i18n/ns/settings.js';

// CONTACT-LINK-ANY-1: on protocol 2 the window hands out only the core's contact link, tells a
// person's link from a node's, and says in plain words that a v1 link or a bare key is old.
const KEY = 'ab'.repeat(32);
const V2 = 'echofog://join?v=2&card=' + 'AbCd'.repeat(80);
const V2S = V2 + '&s=' + 'Zz'.repeat(20);
const V1CONTACT = makeContactLink('dima', KEY);
const B64 = V1CONTACT.slice('fogcontact1:'.length);
const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

const info = (o) => ({ peerId: KEY, protocol: 2, private: false, server: false, ...o });
const cardOf = (text, invite, v2) => linkCard(classifyLink(text), invite, v2);

test('while the protocol is not known yet there is no link of either version', () => {
  const v2Link = { link: V2 };
  for (const v2 of [false, true]) {
    assert.equal(meLinkOf({ known: false, v2, pubKey: KEY, name: 'Ann', v2Link: null }), '');
    assert.equal(meLinkOf({ known: false, v2, pubKey: KEY, name: 'Ann', v2Link }), '');
  }
  assert.equal(meLinkOf({ pubKey: KEY, name: 'Ann' }), '', 'a caller that does not say is not protocol 1');
});

test('a known protocol: 2 gives the core link or nothing, 1 keeps its contact link', () => {
  assert.equal(meLinkOf({ known: true, v2: true, pubKey: KEY, name: 'Ann', v2Link: { link: V2 } }), V2);
  assert.equal(meLinkOf({ known: true, v2: true, pubKey: KEY, name: 'Ann', v2Link: null }), '');
  assert.equal(meLinkOf({ known: true, v2: false, pubKey: KEY, name: 'dima' }), V1CONTACT);
});

test('a failed question about the protocol does not make it protocol 1', () => {
  const protocol = src('stores/protocol.js');
  assert.doesNotMatch(protocol, /catch \(_\) \{\s*v2 = false;/);
  assert.match(protocol, /catch \(_\) \{[^}]*return;/, 'the protocol stays unknown');
});

test('protocol 2: the contact link of a person is a person, never a node', () => {
  // a node behind NAT: its standing contact link is an invitation form (it carries a secret)
  assert.equal(cardOf(V2S, info({ private: true }), true), 'person');
  // a node with a listener: its public card
  assert.equal(cardOf(V2, info({}), true), 'person');
  assert.equal(cardOf('https://h.example/join/#' + V2.slice('echofog://'.length), info({}), true), 'person');
});

test('protocol 2: the link of a server (an entry node) is never a contact', () => {
  assert.equal(cardOf(V2, info({ server: true }), true), 'server');
  assert.equal(cardOf(V2S, info({ server: true, private: true }), true), 'hidden');
  assert.equal(cardOf('noise3://203.0.113.7:443?mask=ab', null, true), 'entry');
  assert.equal(cardOf('echofog://relay/203.0.113.7:4001/' + KEY, null, true), 'server');
});

test('a link not read yet has no card of either kind; a group stays a group', () => {
  assert.equal(cardOf(V2, null, true), 'reading');
  assert.equal(cardOf(V2, null, false), 'reading');
  assert.equal(cardOf('fogroup2:abcdefgh', null, true), 'group');
  assert.equal(linkCard(null, null, true), '');
});

test('protocol 2: a v1 contact link in every shape, and a bare key, are an old link', () => {
  for (const t of [V1CONTACT, KEY, KEY.toUpperCase(), 'echofog://contact/' + B64,
    'https://admiralcore.github.io/echofog/join/#contact/' + B64, 'Add me: ' + V1CONTACT]) {
    assert.equal(cardOf(t, null, true), 'old', t.slice(0, 40));
    assert.deepEqual(readContactBox(t, true), { error: 'chats.err.keyNeedsLink' }, t.slice(0, 40));
  }
});

test('protocol 1 shows its cards as before', () => {
  assert.equal(cardOf(V1CONTACT, null, false), 'contact');
  const v1 = 'echofog://join?v=1&net=echofog&id=' + KEY;
  assert.equal(cardOf(v1, info({ private: true }), false), 'hidden');
  assert.equal(cardOf(v1, info({}), false), 'node');
  assert.equal(cardOf(v1, info({ server: true }), false), 'server');
});

test('the old link text says what to do, with the names the window really shows', () => {
  assert.equal(chats.ru['chats.err.keyNeedsLink'],
    'Это ссылка старой версии. Попросите у контакта новую ссылку: «Мой контакт» → «Скопировать ссылку».');
  assert.equal(chats.en['chats.err.keyNeedsLink'],
    'This is a link of an old version. Ask the contact for a new one: “My contact” → “Copy link”.');
  assert.equal(chats.ru['chats.myContact'], 'Мой контакт');
  assert.equal(chats.ru['chats.copyLink'], 'Скопировать ссылку');
  assert.equal(chats.en['chats.myContact'], 'My contact');
  assert.equal(chats.en['chats.copyLink'], 'Copy link');
});

test('"Open a link" draws the cards by linkCard: no add button for an old link', () => {
  const ol = src('components/OpenLink.svelte');
  assert.match(ol, /\$: card = linkCard\(link, invite, \$isV2\)/);
  assert.match(ol, /card === 'old'[\s\S]*?\$t\('chats\.err\.keyNeedsLink'\)/);
  assert.match(ol, /card === 'contact' \|\| card === 'person'[\s\S]*?on:click=\{addPerson\}/);
  assert.doesNotMatch(ol, /card === 'old'[^{}]*\}\s*<(input|button)/, 'an old link offers nothing to press');
  // a person on protocol 2 is added by the link itself, protocol 1 by the key
  assert.match(ol, /addContact\(card === 'person' \? link\.text : link\.key, name\.trim\(\)\)/);
});

test('the "Me" panel: the key and the v1 link are of protocol 1 only', () => {
  const chatsView = src('views/Chats.svelte');
  assert.match(chatsView, /meLinkOf\(\{ known: \$protocolKnown, v2: \$isV2,/);
  assert.match(chatsView, /\{#if \$protocolKnown && !\$isV2\}\s*<button[^\n]*copyText\('key', \$me\.pubKey\)/, 'the key button is of protocol 1');
  assert.equal(chatsView.match(/\$me\.pubKey/g).length, 2, 'the link maker and the protocol 1 button, nothing else');
  assert.match(chatsView, /\{:else if !myLink\}\s*<p class="small muted">\{\$t\('chats\.linkWaiting'\)\}/, 'no link yet is said in words');
  assert.match(chatsView, /\$t\('chats\.meOldProtocol'\)/, 'protocol 1 says its link does not open on protocol 2');
});

test('settings: on protocol 2 the caption of the key does not call it the way to be added', () => {
  const view = src('views/Settings.svelte');
  assert.match(view, /<div class="lbl">\{\$t\(\$protocolKnown && !\$isV2 \? 'settings\.yourKey' : 'settings\.yourKeyV2'\)\}<\/div>/);
  assert.doesNotMatch(view, /\$t\('settings\.yourKey'\)/, 'the v1 caption is of protocol 1 only');
  assert.equal(settings.ru['settings.yourKeyV2'], 'Ключ для сверки. Чтобы вас добавили: «Мой контакт» → «Скопировать ссылку»');
  assert.equal(settings.en['settings.yourKeyV2'], 'Key for checking who is who. To be added: “My contact” → “Copy link”');
  // protocol 1 as before
  assert.equal(settings.ru['settings.yourKey'], 'Ваш ключ (по нему вас добавляют)');
  assert.equal(settings.en['settings.yourKey'], 'Your key (others add you with it)');
  // said once, in the caption
  assert.equal(settings.ru['settings.keyNotLink'], undefined);
  assert.doesNotMatch(view, /settings\.keyNotLink/);
});

test('the hint of protocol 1, which speaks of the key, shows only when protocol 1 is known', () => {
  assert.match(src('views/Chats.svelte'), /\$t\(\$protocolKnown && !\$isV2 \? 'chats\.meHint' : 'chats\.meHintV2'/);
});

test('an empty list on protocol 2 says that protocol 1 chats are not moved, and the way back', () => {
  assert.match(src('views/Chats.svelte'),
    /\$t\('chats\.empty'\)\}<\/p>\s*\{#if \$isV2\}<p [^>]*>\{\$t\('chats\.emptyMoved'\)\}<\/p>\{\/if\}/);
  assert.equal(chats.ru['chats.emptyMoved'],
    'Контакты, чаты и пространства протокола 1 сюда не переносятся. Они на месте: чтобы вернуться к ним, выберите в настройках версию протокола 1 и перезапустите EchoFog.');
  assert.equal(chats.en['chats.emptyMoved'],
    'Contacts, chats and spaces of protocol 1 are not moved here. They are kept: to go back to them, choose protocol version 1 in Settings and restart EchoFog.');
});

test('the new texts of the "Me" panel are in both languages and do not speak of a key on protocol 2', () => {
  for (const k of ['chats.meHintV2', 'chats.meOldProtocol']) {
    assert.ok(chats.en[k], `en ${k}`);
    assert.match(chats.ru[k] || '', /[а-яё]/i, `ru ${k}`);
  }
  assert.doesNotMatch(chats.ru['chats.meHintV2'], /ключ/i);
  assert.doesNotMatch(chats.en['chats.meHintV2'], /\bkey\b/i);
});

test('the join page does not call a protocol 2 link a node or a hidden node: it may be a person', () => {
  const page = readFileSync(new URL('../../../site/join/index.html', import.meta.url), 'utf8');
  assert.match(page, /var isV2 = isJoin && \/\(\^join\\\?\|&\)v=2\(&\|\$\)\/\.test\(frag\);/);
  assert.match(page, /isV2 \? T\.titleV2 :/);
  assert.match(page, /isV2 \? T\.kindV2 :/);
  assert.match(page, /isV2 \? T\.secretV2 : T\.secret/);
  assert.equal(page.match(/titleV2:/g).length, 2, 'ru and en');
});

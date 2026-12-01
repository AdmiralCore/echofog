import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { byteLength, nameOk, topicOk } from '../src/lib/features/chat/channelText.js';
import chats from '../src/lib/i18n/ns/chats.js';

// A channel's name and topic are counted in bytes, the way the core counts them (32 Cyrillic letters
// are 64 bytes), and they are one line: a line break or a control character is refused. The window
// checks this before it saves, so the field and the save button say so.
test('the name limit counts bytes: 32 Cyrillic letters fit, 33 do not', () => {
  assert.equal(byteLength('я'), 2);
  assert.equal(nameOk('я'.repeat(32)), true);
  assert.equal(nameOk('я'.repeat(33)), false);
  assert.equal(nameOk('a'.repeat(64)), true);
  assert.equal(nameOk('a'.repeat(65)), false);
  assert.equal(nameOk(''), false, 'a channel has a name');
});

test('the topic limit counts bytes: 128 Cyrillic letters fit, 129 do not', () => {
  assert.equal(topicOk('я'.repeat(128)), true);
  assert.equal(topicOk('я'.repeat(129)), false);
  assert.equal(topicOk(''), true, 'a topic may be empty');
});

test('a name or topic is one line: no break and no control character', () => {
  assert.equal(nameOk('a\nb'), false);
  assert.equal(nameOk('a\x01b'), false);
  assert.equal(nameOk('a\tb'), false);
  assert.equal(nameOk('a\x7fb'), false);
  assert.equal(topicOk('тема\nвторая'), false);
  assert.equal(topicOk('x\x00'), false);
});

test('the channel limit text exists in English and Russian', () => {
  for (const lang of ['en', 'ru']) {
    assert.ok(chats[lang]['chats.channelLimits'], `${lang} chats.channelLimits`);
  }
  assert.match(chats.ru['chats.channelLimits'], /64 байт/);
  assert.doesNotMatch(chats.ru['chats.channelLimits'], /символ/);
});

const bar = readFileSync(new URL('../src/lib/features/chat/ChannelBar.svelte', import.meta.url), 'utf8');
const settings = readFileSync(new URL('../src/lib/features/chat/ChannelSettings.svelte', import.meta.url), 'utf8');

test('the window checks the limits in bytes, not with maxlength in characters', () => {
  for (const src of [bar, settings]) {
    assert.doesNotMatch(src, /maxlength="64"|maxlength="256"/, 'maxlength counts characters');
    assert.match(src, /from '\.\/channelText\.js'/);
  }
  assert.match(bar, /if \(a && n && !nameOk\(n\)\) return;/, 'a new name that is too long is not created');
  assert.match(bar, /if \(!ed\.main && !nameOk\(ed\.name\.trim\(\)\)\) return;/, 'a saved name is checked too');
  assert.match(settings, /\$: nameBad = [^\n]*nameOk\(/, 'the settings field knows its name is bad');
  assert.match(settings, /\$: topicBad = [^\n]*topicOk\(/, 'the settings field knows its topic is bad');
  assert.match(settings, /\$: canSave = !nameBad && !topicBad;/, 'the save button is off while either is bad');
});

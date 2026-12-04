import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { parts, cacheFill, choicesWith, chatName, LIMIT_CHOICES, AUTO_CHOICES, NO_LIMIT, PARTS } from '../src/lib/storage.js';
import storage from '../src/lib/i18n/ns/storage.js';

const MB = 1024 * 1024;
const GB = 1024 * MB;
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('the bar is made of the parts that have something in them, each at least 1 percent', () => {
  const p = parts({ total: 1000 * MB, media: 900 * MB, history: 99 * MB, voice: 0, db: 0, logs: 1 * MB });
  assert.deepEqual(p.map((x) => x.key), ['media', 'history', 'logs']);
  assert.equal(p[0].pct, 90);
  assert.ok(p.every((x) => x.pct >= 1));
  assert.deepEqual(parts(null), []);
  assert.deepEqual(parts({ total: 0, media: 0 }), []);
});

test('the cache fill is a fraction and never more than a whole', () => {
  assert.equal(cacheFill({ media: 1 * GB, mediaLimit: 2 * GB }), 0.5);
  assert.equal(cacheFill({ media: 3 * GB, mediaLimit: 2 * GB }), 1);
  assert.equal(cacheFill({ media: 3 * GB, mediaLimit: 0 }), 0);
  assert.equal(cacheFill(null), 0);
});

test('the limits offered never include zero, which would keep nothing; the default 2 GiB is among them', () => {
  assert.ok(LIMIT_CHOICES.every((n) => n > 0));
  assert.ok(LIMIT_CHOICES.includes(2 * GB));
  assert.equal(LIMIT_CHOICES[LIMIT_CHOICES.length - 1], NO_LIMIT);
  assert.equal(AUTO_CHOICES[0], 0); // "ask every time" is the first and the default
  assert.deepEqual([...AUTO_CHOICES].sort((a, b) => a - b), AUTO_CHOICES);
});

test('a value that is not among the usual choices is kept in the list, in order', () => {
  assert.deepEqual(choicesWith([1, 3], 3), [1, 3]);
  assert.deepEqual(choicesWith([1, 3], 2), [1, 2, 3]);
});

test('a chat is named by the chat list, else by a short id', () => {
  const chats = [{ id: 'd:aa', name: 'Alice' }, { id: 'g:g1', name: 'Team' }];
  assert.equal(chatName('d:aa', chats), 'Alice');
  assert.equal(chatName('g:g1', chats), 'Team');
  assert.equal(chatName('d:0123456789abcdef', chats), '01234567…');
  assert.equal(chatName('d:ff', []), 'ff');
});

test('every part of the bar has a name in both languages, and the languages have the same keys', () => {
  for (const lang of ['en', 'ru']) for (const p of PARTS) assert.ok(storage[lang]['storage.part.' + p.key], `${lang} ${p.key}`);
  assert.deepEqual(Object.keys(storage.en).sort(), Object.keys(storage.ru).sort());
});

test('Russian texts are in a neutral form and every plural has its forms', () => {
  for (const [k, v] of Object.entries(storage.ru)) {
    const texts = typeof v === 'string' ? [v] : Object.values(v);
    for (const s of texts) {
      assert.match(s, /[А-Яа-яЁё]/, k);
      assert.doesNotMatch(s, /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*|выбери[а-я]*|нажми[а-я]*|удалил[а-я]*)([^А-Яа-яЁё]|$)/, k);
    }
    if (typeof v === 'object') assert.ok(v.one && v.few && v.many && v.other, `${k} plural forms`);
  }
});

test('the card is in Settings, found by its words, and the file card shows what was removed', () => {
  const settings = read('../src/lib/views/Settings.svelte');
  assert.match(settings, /StorageCard\.svelte/);
  assert.match(settings, /id: 'storage', g: 'app'/);
  assert.match(settings, /shown\('storage'\)/);
  const card = read('../src/lib/components/FileCard.svelte');
  assert.match(card, /files\.cleared/);
  assert.match(card, /pin\(file\.fid/);
  const sc = read('../src/lib/components/StorageCard.svelte');
  for (const call of ['GetStorageUsage', 'ClearMediaCache', 'SetMediaLimit', 'SetAutoDownload']) assert.match(sc, new RegExp(call));
  // voice messages have a setting of their own beside that of pictures and video
  assert.ok(sc.includes('checked={u.voiceAutoDownload}'), 'the switch shows the setting');
  assert.ok(sc.includes('App.SetVoiceAutoDownload(e.detail)'), 'and sets it');
  const words = read('../src/lib/i18n/ns/storage.js');
  assert.ok(words.includes("'storage.voiceAuto': 'Голосовые загружать сразу'"), 'in words');
  assert.equal(words.split("'storage.voiceAuto':").length, 3, 'both languages');
  assert.ok(!words.includes('Голосовые сообщения загружаются всегда'), 'the old promise is gone');
  // clearing asks first
  assert.match(sc, /confirming/);
});

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  TONES, parseTone, toneMetadata, withTone, quickInput, searchText, toneClass,
} from '../src/lib/tones.js';
import chats from '../src/lib/i18n/ns/chats.js';

const NINE = ['whisper', 'shout', 'cry', 'sad', 'scared', 'joy', 'sarcasm', 'love', 'mystic'];

test('the nine tones are the codes of the spec', () => {
  assert.deepEqual([...TONES].sort(), [...NINE].sort());
  assert.equal(new Set(TONES).size, 9);
});

test('a tone is read from the same metadata as a drawing', () => {
  const doodle = { v: 1, layer: 0, strokes: [{ t: 0, w: 6, c: 2, p: 'ABAAgAICMAAA' }] };
  const meta = withTone(JSON.stringify({ doodle }), 'love');
  assert.equal(parseTone(meta), 'love');
  assert.deepEqual(JSON.parse(meta).doodle, doodle, 'the drawing is kept untouched');
  const cleared = withTone(meta, '');
  assert.equal(JSON.parse(cleared).tone, undefined);
  assert.deepEqual(JSON.parse(cleared).doodle, doodle);
  assert.equal(withTone('', 'joy'), toneMetadata('joy'));
  assert.equal(toneMetadata('opera'), '', 'an unknown name is not written');
});

test('unknown and absent tones are plain text', () => {
  for (const meta of ['', 'not json', 'null', '[]', '"shout"', '{}', '{"tone":null}', '{"tone":1}',
    '{"tone":["shout"]}', '{"tone":"opera"}', '{"tone":"Shout"}', '{"doodle":{"v":1,"layer":0,"strokes":[]}}']) {
    assert.equal(parseTone(meta), '', meta);
  }
  for (const name of NINE) assert.equal(parseTone(toneMetadata(name)), name);
});

test('quick inputs keep all the text', () => {
  assert.deepEqual(quickInput('!!привет мир'), { text: 'привет мир', tone: 'shout' });
  assert.deepEqual(quickInput('!! привет'), { text: 'привет', tone: 'shout' });
  assert.deepEqual(quickInput('..только между нами'), { text: 'только между нами', tone: 'whisper' });
  assert.deepEqual(quickInput('.. тихо'), { text: 'тихо', tone: 'whisper' });
  // nothing is special unless the whole prefix is there and real text follows it
  for (const text of ['', '!!', '..', '!!!', '...', '!!   ', '.. ', 'привет!!', 'привет .. мир', '!привет', '.привет']) {
    assert.deepEqual(quickInput(text), { text, tone: '' }, text);
  }
});

test('search looks at the text and never at the tone', () => {
  assert.equal(searchText({ text: 'Привет', meta: toneMetadata('shout') }), 'привет');
  assert.equal(searchText({ text: 'Привет', meta: toneMetadata('shout') }).includes('shout'), false);
  assert.equal(searchText({ text: 'док', file: { name: 'Отчёт.pdf' } }), 'отчёт.pdf док');
  assert.equal(searchText({ text: 'x', meta: '{"tone":"love"}' }), 'x');
  assert.equal(searchText({}), '');
});

test('reduce motion turns the animation off and keeps the static look', () => {
  assert.equal(toneClass('whisper', true), 'tone tone-whisper still');
  assert.equal(toneClass('whisper', false), 'tone tone-whisper anim');
  assert.match(toneClass('shout', true), /tone-shout/, 'the look stays');
  assert.doesNotMatch(toneClass('shout', true), /anim/);
  assert.equal(toneClass('opera', false), '');
  assert.equal(toneClass('', false), '');
});

test('the bubble has a look for every tone and honours both reduce-motion settings', () => {
  const bubble = readFileSync(new URL('../src/lib/features/chat/MessageBubble.svelte', import.meta.url), 'utf8');
  for (const name of NINE) assert.match(bubble, new RegExp(`\\.tone-${name}\\b`), name);
  assert.match(bubble, /prefers-reduced-motion: reduce/, 'the system setting');
  assert.match(bubble, /\.tone\.still/, 'the user switch from MSG-FUN-1');
});

test('every tone has English and Russian words, without promises', () => {
  for (const lang of ['en', 'ru']) {
    const d = chats[lang];
    for (const key of ['chats.tone', 'chats.tone.none', 'chats.tone.hint', 'chats.tone.quick']) {
      assert.ok(d[key], `${lang} ${key}`);
    }
    for (const name of NINE) {
      const text = d['chats.tone.' + name];
      assert.ok(text, `${lang} ${name}`);
      assert.doesNotMatch(text, /безопасн|защищ|secure|safe/i, `${lang} ${name}`);
    }
  }
  assert.match(chats.ru['chats.tone.whisper'], /[А-Яа-яЁё]/);
});

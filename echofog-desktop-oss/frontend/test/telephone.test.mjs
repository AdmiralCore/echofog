import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  parsePhone, startMetadata, moveMetadata, leaveMetadata, slideshow, secondsLeft, PHONE_LIMITS,
} from '../src/lib/telephone.js';
import { encodePoints } from '../src/lib/doodles.js';
import tel from '../src/lib/i18n/ns/telephone.js';

const A = 'a'.repeat(64), B = 'b'.repeat(64), C = 'c'.repeat(64);
const G = '0'.repeat(31) + '1';
const stroke = () => ({ t: 0, w: 6, c: 2, tool: 'pen', p: encodePoints([{ t: 0, x: 5, y: 5, pressure: 128 }, { t: 30, x: 50, y: 60, pressure: 128 }]) });

test('an old client and a void block read as plain text', () => {
  for (const meta of ['', 'text', 'null', '[]', '{}', '{"phone":null}', '{"phone":{"v":2,"k":"start"}}',
    '{"phone":{"v":1,"k":"fly"}}', '{"phone":[]}', '{"tone":"joy"}',
    '{"doodle":{"v":1,"layer":0},"phone":{"v":1,"k":"leave","g":"' + G + '"}}']) {
    assert.equal(parsePhone(meta), null, meta);
  }
});

test('a start and the moves are written as the spec says and read back', () => {
  const s = startMetadata([A, B, C], 'кот в сапогах');
  assert.deepEqual(JSON.parse(s), { phone: { v: 1, k: 'start', players: [A, B, C], word: 'кот в сапогах' } });
  assert.equal(parsePhone(s).k, 'start');
  const d = moveMetadata({ game: G, kind: 'draw', n: 1, prev: G, strokes: [stroke()] });
  const p = parsePhone(d);
  assert.equal(p.k, 'draw');
  assert.equal(p.d.layer, 0);
  assert.ok(d.length <= 4096);
  const w = JSON.parse(moveMetadata({ game: G, kind: 'word', n: 2, prev: G, word: 'гусь' }));
  assert.deepEqual(w.phone, { v: 1, k: 'word', g: G, n: 2, prev: G, w: 'гусь' });
  assert.deepEqual(JSON.parse(leaveMetadata(G)).phone, { v: 1, k: 'leave', g: G });
  const sk = JSON.parse(moveMetadata({ game: G, kind: 'skip', n: 3, prev: G }));
  assert.deepEqual(sk.phone, { v: 1, k: 'skip', g: G, n: 3, prev: G });
});

test('what the spec limits is refused before sending', () => {
  assert.throws(() => startMetadata([A, B], 'w'), /players/);
  assert.throws(() => startMetadata([A, B, B], 'w'), /players/);
  assert.throws(() => startMetadata(Array.from({ length: 9 }, (_, i) => String(i).repeat(64)), 'w'), /players/);
  assert.throws(() => startMetadata([A, B, C], ''), /word/);
  assert.throws(() => startMetadata([A, B, C], 'я'.repeat(41)), /word/);
  assert.throws(() => moveMetadata({ game: G, kind: 'word', n: 1, prev: G, word: 'a\nb' }), /word/);
  // ten times the strokes of one layer
  assert.throws(() => moveMetadata({ game: G, kind: 'draw', n: 1, prev: G, strokes: Array.from({ length: 640 }, stroke) }), /drawing/);
  assert.throws(() => moveMetadata({ game: G, kind: 'draw', n: 1, prev: G, strokes: [] }), /drawing/);
});

test('the slideshow does not move by itself under reduced motion and never goes faster than a second', () => {
  const chain = [{ kind: 'word', word: 'кот' }, { kind: 'draw', author: B }, { kind: 'word', author: C, word: 'гусь' }];
  const moving = slideshow(chain, false);
  assert.equal(moving.auto, true);
  assert.ok(moving.pauseMs >= 1000);
  assert.equal(moving.slides.length, 3);
  const still = slideshow(chain, true);
  assert.equal(still.auto, false, 'a deliberate press only');
  assert.equal(still.slides.length, 3);
  assert.ok(PHONE_LIMITS.minPauseMs >= 1000);
});

test('the countdown runs on the receiver clock', () => {
  const open = { openedMs: 1_000_000, limitMs: 120_000 };
  assert.equal(secondsLeft(open, 1_000_000), 120);
  assert.equal(secondsLeft(open, 1_060_500), 60);
  assert.equal(secondsLeft(open, 1_200_000), 0, 'it never goes below zero');
});

test('every text has English and Russian, in the neutral form, without promises of secrecy', () => {
  assert.deepEqual(Object.keys(tel.en).sort(), Object.keys(tel.ru).sort());
  for (const lang of ['en', 'ru']) {
    for (const [k, v] of Object.entries(tel[lang])) {
      assert.ok(v && v.length > 0, `${lang} ${k}`);
      assert.doesNotMatch(v, /безопасн|защищ|секретн|secure|secret/i, `${lang} ${k}`);
    }
  }
  assert.doesNotMatch(Object.values(tel.ru).join(' '), /\b(ты|тебя|тебе|твой|нарисуй|напиши)\b/i, 'the neutral form');
  assert.match(tel.ru['telephone.title'], /[А-Яа-яЁё]/);
  assert.match(tel.en['telephone.hidden'], /not|doesn/i, 'the hiding is said to be a game rule, not a lock');
});

test('the message bubble takes the game card once, in one place', () => {
  const bubble = readFileSync(new URL('../src/lib/features/chat/MessageBubble.svelte', import.meta.url), 'utf8');
  assert.equal((bubble.match(/<PhoneCard\b/g) || []).length, 1);
  assert.equal((bubble.match(/import PhoneCard\b/g) || []).length, 1);
});

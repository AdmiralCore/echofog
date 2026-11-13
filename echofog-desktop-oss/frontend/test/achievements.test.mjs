import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cardOf, cardFileName, confettiAllowed, confettiPieces, GLYPHS } from '../src/lib/achievements.js';
import ach from '../src/lib/i18n/ns/achieve.js';

const IDS = ['messages-1000', 'midnight-50', 'combo-master', 'year-together', 'first-call', 'circle-10'];

// A translator stand-in: the test checks which fields reach the card, not the words. The real
// strings never contain the achievement key, so neither does this stand-in.
const t = (key) => {
  if (key.endsWith('.title')) return 'A title';
  if (key.endsWith('.hint')) return 'A rule';
  if (key === 'ach.cardProgress') return '1 of 2';
  return 'EchoFog';
};

// A full achievement as the core hands it over, plus the private things a log message carries.
// None of the private values may reach the card.
const item = {
  id: 'messages-1000',
  kind: 'personal',
  progress: 1000,
  goal: 1000,
  unlocked: true,
  at: 1770000000000,
  conv: 'c0ffee'.repeat(5) + 'c0ff',
  peer: 'deadbeef'.repeat(8),
  chatName: 'Alice',
  groupName: 'Secret Space',
  file: 'passport-scan.pdf',
  message: 'the text of a message',
};

test('the card has only the allowed fields', () => {
  const c = cardOf(item, t);
  assert.deepEqual(Object.keys(c).sort(), ['footer', 'glyph', 'hint', 'progress', 'title']);
  assert.equal(c.title, 'A title');
  assert.equal(c.hint, 'A rule');
  assert.equal(c.progress, '1 of 2');
  assert.equal(c.footer, 'EchoFog');
  assert.equal(c.glyph, GLYPHS['messages-1000']);
});

test('the card carries no key, address, name, file name or id', () => {
  const text = JSON.stringify(cardOf(item, t));
  for (const secret of [item.conv, item.peer, item.chatName, item.groupName, item.file, item.message,
    'c0ffee', 'deadbeef', 'passport', 'Secret Space', 'Alice', 'messages-1000']) {
    assert.ok(!text.includes(secret), `the card must not contain ${secret}`);
  }
});

test('the saved picture has a fixed name with no user data', () => {
  assert.equal(cardFileName(item), 'echofog-achievement.png');
  assert.equal(cardFileName({ ...item, chatName: 'Alice' }), 'echofog-achievement.png');
});

test('reduced motion turns the confetti off, the static card stays', () => {
  assert.equal(confettiAllowed(true), false);
  assert.equal(confettiAllowed(false), true);
  assert.deepEqual(confettiPieces(true), []);
  const pieces = confettiPieces(false, 20);
  assert.equal(pieces.length, 20);
  for (const p of pieces) {
    assert.equal(typeof p.x, 'number');
    assert.equal(typeof p.delay, 'number');
    assert.equal(typeof p.duration, 'number');
    assert.ok(p.x >= 0 && p.x <= 100);
  }
});

test('every achievement and the switch have English and Russian text', () => {
  for (const lang of ['en', 'ru']) {
    for (const id of IDS) {
      assert.ok(ach[lang][`ach.${id}.title`], `${lang} ${id} title`);
      assert.ok(ach[lang][`ach.${id}.hint`], `${lang} ${id} hint`);
      assert.ok(GLYPHS[id], `${id} has a drawing`);
    }
    for (const k of ['ach.title', 'ach.subtitle', 'ach.personal', 'ach.shared', 'ach.hidden',
      'ach.saveCard', 'ach.cardProgress', 'ach.cardFooter', 'settings.achieveTitle', 'settings.achieveHint']) {
      assert.ok(ach[lang][k], `${lang} ${k}`);
    }
  }
});

test('the texts make no security promise', () => {
  for (const [k, v] of Object.entries({ ...ach.en, ...ach.ru })) {
    assert.doesNotMatch(v, /safe|secure|unbreakable|undetect|безопас|неотличим|невозможно/i, k);
  }
});

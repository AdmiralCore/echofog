import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cardOf, cardFileName, confettiAllowed, confettiPieces, GLYPHS } from '../src/lib/achievements.js';

// A translator stand-in: the test checks which fields reach the card, not the words.
const t = (key) => `t:${key}`;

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
  assert.equal(c.title, 't:ach.messages-1000.title');
  assert.equal(c.hint, 't:ach.messages-1000.hint');
  assert.equal(c.progress, 't:ach.cardProgress');
  assert.equal(c.footer, 't:ach.cardFooter');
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

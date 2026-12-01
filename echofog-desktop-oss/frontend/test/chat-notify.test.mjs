import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { NOTIFY_MODES, MUTE_CHOICES, muteUntilFor, threadFollowed } from '../src/lib/notifychoices.js';
import ns from '../src/lib/i18n/ns/chatnotify.js';

// WIRE-CHAT-NOTIFY-1: what the window can ask of a chat's notifications: the three modes the core names, the mute
// choices (an hour, eight hours, until turned back on: unix seconds, 0 clears it), and texts in both languages.
test('the notification modes are the three the core names', () => {
  assert.deepEqual(NOTIFY_MODES, ['all', 'mentions', 'none']);
});

test('mute choices: an hour, eight hours, and until turned back on', () => {
  assert.deepEqual(MUTE_CHOICES, ['1h', '8h', 'on']);
  assert.equal(muteUntilFor('1h', 1000), 1000 + 3600);
  assert.equal(muteUntilFor('8h', 1000), 1000 + 8 * 3600);
  assert.equal(muteUntilFor('on', 1000), 0, 'turned back on: cleared');
  assert.equal(muteUntilFor('nope', 1000), 0);
});

test('every text is in Russian and English, in a neutral form', () => {
  const keys = Object.keys(ns.en);
  assert.ok(keys.length >= 6);
  for (const k of keys) {
    assert.ok(typeof ns.ru[k] === 'string' && ns.ru[k].length > 0, `ru: ${k}`);
    assert.ok(typeof ns.en[k] === 'string' && ns.en[k].length > 0, `en: ${k}`);
  }
});

// WIRE-CHAT-NOTIFY-1b: the thread's follow switch reads the chat's followed roots
test('a thread is followed when its root is in the list the node gives', () => {
  assert.equal(threadFollowed(['m1', 'm2'], 'm2'), true);
  assert.equal(threadFollowed(['m1'], 'm2'), false);
  assert.equal(threadFollowed(null, 'm2'), false, 'no list: not followed');
  assert.equal(threadFollowed(['m1'], ''), false, 'no root: not followed');
});

test('the thread panel has the follow switch, wired to the choices module', () => {
  const src = readFileSync(new URL('../src/lib/features/chat/ThreadPanel.svelte', import.meta.url), 'utf8');
  assert.match(src, /followThread\(/, 'the switch follows or stops');
  assert.match(src, /chatnotify\.follow/, 'its text');
});

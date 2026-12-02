import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { NOTIFY_MODES, MUTE_CHOICES, muteUntilFor, threadFollowed, soundFor } from '../src/lib/notifychoices.js';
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

// WIRE-CHAT-NOTIFY-1c: the choice reaches the sound. A chat silenced for a while, or set to nothing, makes no sound;
// set to mentions only, it makes one only when a mention waits. The sound is decided by one rule, soundFor.
test('soundFor: silenced until a time, nothing, mentions only, or all', () => {
  assert.equal(soundFor({ mode: 'all', mutedUntil: 0, nowSec: 1000, mention: false }), true);
  assert.equal(soundFor({ mode: 'all', mutedUntil: 2000, nowSec: 1000, mention: true }), false, 'silenced for a while');
  assert.equal(soundFor({ mode: 'all', mutedUntil: 500, nowSec: 1000, mention: false }), true, 'the silence has run out');
  assert.equal(soundFor({ mode: 'none', mutedUntil: 0, nowSec: 1000, mention: true }), false);
  assert.equal(soundFor({ mode: 'mentions', mutedUntil: 0, nowSec: 1000, mention: false }), false);
  assert.equal(soundFor({ mode: 'mentions', mutedUntil: 0, nowSec: 1000, mention: true }), true);
});

test('the chat store decides the sound with soundFor, from the node\'s choice', () => {
  const src = readFileSync(new URL('../src/lib/stores/chats.js', import.meta.url), 'utf8');
  assert.match(src, /soundFor\(/, 'the sound is decided by the choice');
  assert.match(src, /App\.ChatNotify\(/, 'the mode is read from the node');
  assert.match(src, /App\.ChatMutedUntil\(/, 'the silence is read from the node');
});

// WIRE-CHAT-NOTIFY-1c: the silence is shown (until when), and the thread switch shows a node's refusal and sends the
// direction it means (the state it is turned to, not the one it had)
test('the notification control shows the silence until when, and the thread switch says when the node refuses', () => {
  const notify = readFileSync(new URL('../src/lib/features/chat/NotifyChoice.svelte', import.meta.url), 'utf8');
  assert.match(notify, /chatnotify\.mutedUntil/, 'a silenced chat says until when');
  assert.ok(ns.en['chatnotify.mutedUntil'] && ns.ru['chatnotify.mutedUntil'], 'its text in both languages');
  const panel = readFileSync(new URL('../src/lib/features/chat/ThreadPanel.svelte', import.meta.url), 'utf8');
  assert.match(panel, /followThread\(conv\.ref, r, !followed\)/, 'sends the state it is turned to');
  assert.match(panel, /followErr/, 'a refused change is shown, not swallowed');
});

// WIRE-CHAT-NOTIFY-1d: the sound's inputs are real. A mention is the message's own `mentioned` flag (the conversation has
// no `mentions` count); a join request sounds through the same rule as a message; a reply in a followed thread sounds.
test('a mention is the message\'s own flag, not a count the conversation does not have', () => {
  const src = readFileSync(new URL('../src/lib/stores/chats.js', import.meta.url), 'utf8');
  assert.doesNotMatch(src, /d\.mentions/, 'the conversation DTO has no mentions count');
  assert.match(src, /mentioned/, 'the message says it names the user');
});

test('a join request sounds through the same rule as a message (a mention: it needs a moderator)', () => {
  const src = readFileSync(new URL('../src/lib/stores/chats.js', import.meta.url), 'utf8');
  const i = src.indexOf("case 'requests'");
  assert.ok(i >= 0, 'the request case exists');
  const body = src.slice(i, src.indexOf('break;', i));
  assert.doesNotMatch(body, /play\('receive'/, 'no direct sound for a request');
  assert.match(body, /playIfAllowed\(/, 'through the rule');
});

test('a reply in a followed thread sounds: follow is read from the node and reaches the sound', () => {
  const src = readFileSync(new URL('../src/lib/stores/chats.js', import.meta.url), 'utf8');
  assert.match(src, /App\.ChatFollowing\(/, 'the followed threads are read from the node');
  assert.match(src, /playIfAllowed\(ev\.ref/, 'the followed reply goes through the same rule');
});

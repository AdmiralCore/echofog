import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { bellMuteUntil } from '../src/lib/notifychoices.js';

// PHONE-MUTE-DM-1: the bell in a contact's card used to silence only this window's own sounds; on the phone the
// notification comes from the node, so the bell must set the node's silence too (SetChatMutedUntil).
test('the bell silences the chat until it is turned back on: a time far ahead, and 0 to clear', () => {
  assert.ok(bellMuteUntil(true) > 4000000000, 'silenced far ahead');
  assert.equal(bellMuteUntil(false), 0, 'cleared');
});

test('the bell of a contact card tells the node, with the chat ref', () => {
  const store = readFileSync(new URL('../src/lib/stores/chats.js', import.meta.url), 'utf8');
  assert.match(store, /export function toggleMuted\(id, ref\)/, 'the store takes the ref');
  assert.match(store, /App\.SetChatMutedUntil\(ref, bellMuteUntil\(/, 'and sets the node\'s silence');
  const card = readFileSync(new URL('../src/lib/features/chat/ContactProfile.svelte', import.meta.url), 'utf8');
  assert.match(card, /toggleMuted\(conv\.id, conv\.ref\)/, 'the card passes the ref');
});

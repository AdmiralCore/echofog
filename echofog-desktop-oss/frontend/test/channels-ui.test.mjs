import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// A text channel is no place to ring anybody: the head of a space offers no call at all, and a
// space's calls live in its voice rooms. This used to fall back to a whole-space call whenever the
// space had no room yet, which is the button the owner saw and pressed with no call to make.
const header = readFileSync(new URL('../src/lib/features/chat/ChatHeader.svelte', import.meta.url), 'utf8');
const conv = readFileSync(new URL('../src/lib/views/Conversation.svelte', import.meta.url), 'utf8');

test('the head of a space offers no call: calls belong to its voice rooms', () => {
  assert.match(header, /\$: calls = !space;/, 'only a chat keeps the call buttons');
  assert.doesNotMatch(header, /hasRooms/, 'the fallback that rang a whole space is gone');

  const gate = header.match(/\{#if calls\}([\s\S]*?)\{\/if\}/);
  assert.ok(gate, 'the call buttons sit behind their own condition');
  assert.match(gate[1], /dispatch\('call', false\)/, 'the phone button is the one behind it');
  assert.match(gate[1], /dispatch\('call', true\)/, 'the video button is the one behind it');

  assert.doesNotMatch(conv, /hasRooms/, 'the view no longer passes a room count to the head');
  assert.match(header, /\{conv\.kind === 'group'\}|space = conv\.kind === 'group'/, 'a space is the group kind');
});

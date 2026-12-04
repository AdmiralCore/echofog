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

  // (a phone offers the video button, and the calls of a group, only when it can make them)
  const gate = header.match(/\{#if calls && [^}]*\}([\s\S]*?)\{\/if\}\s*\{\/if\}/);
  assert.ok(gate, 'the call buttons sit behind their own condition');
  assert.match(gate[1], /dispatch\('call', false\)/, 'the phone button is the one behind it');
  assert.match(gate[1], /dispatch\('call', true\)/, 'the video button is the one behind it');

  assert.doesNotMatch(conv, /hasRooms/, 'the view no longer passes a room count to the head');
  assert.match(header, /\{conv\.kind === 'group'\}|space = conv\.kind === 'group'/, 'a space is the group kind');
});

// The call layer names people by their device id; the rest of the window (the account, the address
// book) knows the peer id. In a room the two must not both be counted: the owner saw himself twice,
// once as "You" and once by the hex of his own device.
const row = readFileSync(new URL('../src/lib/features/chat/ChannelRow.svelte', import.meta.url), 'utf8');
const tile = readFileSync(new URL('../src/lib/components/call/ParticipantTile.svelte', import.meta.url), 'utf8');

test('my own row in a room is the call self, not the account peer: no second me', () => {
  assert.match(row, /\$: selfId = \(inRoom === ch\.id && \$callState\.self\) \|\| \$me\.id;/,
    'the room I am in takes the call self');
  assert.match(row, /new Set\(\[selfId,/, 'the roster is deduplicated by that id');
  assert.doesNotMatch(row, /new Set\(\[\$me\.id,/, 'the account peer id is no longer what the room counts');
  assert.match(row, /id === selfId \? \$t\('chats\.You'\)/, 'the row is named "You" by that id');

  assert.match(tile, /\$: name = isSelf \? \$t\('chats\.You'\) : \$peerName\(peer\);/,
    'my own tile is "You", not the hex of the device');
});

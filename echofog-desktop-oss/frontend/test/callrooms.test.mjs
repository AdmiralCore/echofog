import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

// The keep-alive timer of a voice room can fire once more just after the last member closed it.
// The backend keeps a tombstone for the call, and so must the store: otherwise the one who closed
// the room gets it back in the live row and the mini player for the tombstone's whole lifetime.
test('a keep-alive released after the end of a room is not announced again', () => {
  const s = src('stores/call.store.js');
  assert.match(s, /const ROOM_CLOSED_MS = 150_000/, 'the store remembers a closed room for the backend tombstone window');
  assert.match(s, /function roomJustClosed\(/, 'a closed room has a name in the store');
  assert.match(s, /function markRoomClosed\(/, 'closing a room marks it');

  const announceAt = s.indexOf('function announceGroupCall');
  const announce = s.slice(announceAt, s.indexOf('callState.subscribe', announceAt));
  assert.match(announce, /if \(roomJustClosed\(chat, st\.callId\)\) return;/, 'the announcement refuses a closed call');
  assert.ok(
    announce.indexOf('roomJustClosed(') < announce.indexOf('KeepRoomCallAlive'),
    'the closed-room check comes before the keep goes to the node',
  );

  const end = s.slice(s.indexOf('export async function endCall'), s.indexOf('export function toggleMute'));
  assert.ok(end.indexOf('markRoomClosed(') !== -1, 'endCall marks the call it closes');
  assert.ok(
    end.indexOf('markRoomClosed(') < end.indexOf('EndRoomCall('),
    'the mark is set before the end reaches the node, or a timer in flight slips through',
  );
});

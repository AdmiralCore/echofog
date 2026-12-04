import { writable, get } from 'svelte/store';
import { callState, callService } from '../services/call.service.js';
import { peerInfo, endCall, startCall, forgetRoom } from './call.store.js';

// The second room of a voice channel (K6): the node tells of it, or has moved us into the common one.

export const otherRoom = writable(null);

const roomOf = (ev) => ({ chatId: 'g:' + ev.groupId, room: ev.room, callId: ev.callId, coordinator: ev.coordinator, count: ev.count || 0 });
// whether we are in a call of that room, and not in the one told of
const here = (o, st, info) => (st.inCall || st.connecting) && info.chatId === o.chatId && info.room === o.room && st.callId !== o.callId;
const peerOf = (o, info) => ({ alias: info.alias, callId: o.callId, coordinator: o.coordinator, chatId: o.chatId, room: o.room });
// a microphone and a sound that are off stay off: the move must not make anybody heard
const soundOf = (state) => ({ muted: !!state.isMicMuted, deaf: !!state.isDeafened });

export function otherRoomSeen(ev) {
  otherRoom.set(ev.count > 0 ? roomOf(ev) : null);
}

export function otherRoomView(other, state, info, chatId) {
  return other && other.chatId === chatId && here(other, state, info) ? { n: other.count } : null;
}

/** We go to the other room by our own choice: the call we are in is left as any call is. */
export async function goToOther() {
  const other = get(otherRoom), state = get(callState), info = get(peerInfo);
  if (!other || !here(other, state, info)) return;
  otherRoom.set(null);
  await endCall();
  await startCall(peerOf(other, info), state.isCameraOn, soundOf(state));
}

/** The node has moved us and has left the old call itself: only the media follow. */
export async function followMove(ev) {
  const to = roomOf(ev), state = get(callState), info = get(peerInfo);
  if (!here(to, state, info)) return false;
  otherRoom.set(null);
  await callService.leaveCall();
  forgetRoom();
  return !!(await startCall(peerOf(to, info), state.isCameraOn, soundOf(state)));
}

export function otherRoomEnded(callId) {
  otherRoom.update((o) => (o && o.callId === callId ? null : o));
}

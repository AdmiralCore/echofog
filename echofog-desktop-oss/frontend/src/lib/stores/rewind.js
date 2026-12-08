import { writable, get } from 'svelte/store';
import { App } from '../api.js';
import { callBus } from '../callevents.js';
import { planSeek, chunkPlan, NOTE_HOLD } from '../rewind.js';
import { peerInfo } from './call.store.js';
import { chats } from './chats.js';

// Going back in a watched stream and clips (the rewind spec of protocol v2). The core keeps the buffer and decides
// where going back lands and whether an export is allowed; the store asks it and keeps the last answers.

/** The status of each watched stream by id, as the core reported it last. */
export const rewindStatus = writable({});
/** The last note "somebody cut a clip" of the room, for the tile: { stream, seconds, from, at }. */
export const clipNote = writable(null);

let noteTimer;
callBus.on('clip', (ev) => {
  clipNote.set({ stream: ev.stream, seconds: ev.seconds, from: ev.from, at: Date.now() });
  clearTimeout(noteTimer);
  noteTimer = setTimeout(() => clipNote.set(null), NOTE_HOLD);
});

/** Asks the core for the status of a stream and keeps it. */
export async function refreshStatus(streamId) {
  try {
    const st = await App.StreamRewindStatus(streamId);
    rewindStatus.update((m) => ({ ...m, [streamId]: st }));
    return st;
  } catch (_) {
    return null;
  }
}

/** Goes back (delta > 0) or forward (delta < 0) by this many seconds; returns what the core did. */
export async function seek(streamId, delta) {
  const st = get(rewindStatus)[streamId];
  const plan = planSeek(st, delta);
  if (plan.kind === 'none') return { kind: 'none' };
  try {
    if (plan.kind === 'live') {
      await App.ReturnStreamLive(streamId);
      await refreshStatus(streamId);
      return { kind: 'live' };
    }
    const next = await App.RewindStreamBack(streamId, plan.back);
    rewindStatus.update((m) => ({ ...m, [streamId]: next }));
    return { kind: 'back', short: !!(plan.short || next.short) };
  } catch (err) {
    await refreshStatus(streamId);
    return { kind: 'error', message: (err && (err.message || String(err))) || '' };
  }
}

/** Back to the live stream. */
export async function goLive(streamId) {
  try {
    await App.ReturnStreamLive(streamId);
  } catch (_) { /* already live */ }
  return refreshStatus(streamId);
}

/** Cuts a clip. The core refuses when the room or the stream has clips off, whatever the screen shows. */
export async function cutClip(streamId, seconds) {
  try {
    return { clip: await App.ExportStreamClip(streamId, seconds) };
  } catch (err) {
    return { error: (err && (err.message || String(err))) || '' };
  }
}

/** The clip for the preview: read in pieces of 4 MiB into a blob address. */
export async function previewUrl(path, size) {
  const parts = [];
  for (const at of chunkPlan(size)) {
    const r = await App.ClipChunk(path, at);
    const bin = atob(r.data);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    parts.push(bytes);
  }
  return URL.createObjectURL(new Blob(parts, { type: 'video/mp4' }));
}

/** The chat the clip goes to: the chat of the call. null when there is none to send to. */
export function chatTarget() {
  const chatId = get(peerInfo).chatId || '';
  if (chatId.startsWith('g:')) return { kind: 'group', id: chatId.slice(2), room: get(peerInfo).room || '' };
  const conv = get(chats).find((c) => c.id === chatId);
  if (conv && conv.pubKey) return { kind: 'dm', id: conv.pubKey, room: '' };
  return null;
}

/** Offers the clip to the chat of the call as an ordinary file. */
export async function sendClip(target, clip, { callId, streamId, seconds }) {
  await App.SendClipToChat(target.kind, target.id, clip.path, target.room, callId || '', streamId, Math.round(seconds));
}

/** Removes a clip that was not sent. */
export async function discardClip(path) {
  try {
    await App.DiscardClip(path);
  } catch (_) { /* already gone */ }
}

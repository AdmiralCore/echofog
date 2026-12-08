// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get, writable } from 'svelte/store';
import { App } from '../api.js';
import { playEvent } from '../sounds.js';
import { activeGroupCalls, chats, channels, inCall } from './chats-state.js';
import { toggleBell, mutedWith, resolveMode, soundFor } from '../notifychoices.js';

export function setGroupCall(chatId, call) {
  activeGroupCalls.update((m) => {
    if (call) return { ...m, [chatId]: call };
    const { [chatId]: _, ...rest } = m;
    return rest;
  });
}

// the core forgets a call nobody announced for a while: ask it, so finished calls disappear
export async function refreshGroupCalls() {
  for (const c of get(chats)) {
    if (c.kind !== 'group') continue;
    try {
      const call = await App.ActiveGroupCall(c.groupId);
      setGroupCall(c.id, call && call.callId ? { callId: call.callId, coordinator: call.coordinator, from: call.from } : null);
    } catch (_) { /* node not started */ }
  }
}
/** Chats whose new messages make no sound (kept on this device). */
export const muted = writable(new Set((() => {
  try { return JSON.parse(localStorage.getItem('echofog.muted') || '[]'); } catch (_) { return []; }
})()));
/** Silences or unsilences a chat in this window and at the node (the phone's notification is the node's); a refusal throws and nothing changes. */
export async function toggleMuted(id, ref) {
  const next = await toggleBell(get(muted), id, ref, (r, until) => App.SetChatMutedUntil(r, until), Math.floor(Date.now() / 1000));
  saveMuted(next);
}
export function saveMuted(next) {
  try { localStorage.setItem('echofog.muted', JSON.stringify([...next])); } catch (_) { /* private mode */ }
  muted.set(next);
}
// the node keeps the silence, and another device of the account may change it
export async function mutedFromNode(id, ref) {
  try {
    const until = (await App.ChatMutedUntil(ref)) || 0;
    const next = mutedWith(get(muted), id, until, Math.floor(Date.now() / 1000));
    if (next !== get(muted)) saveMuted(next);
  } catch (_) { /* the node does not answer: the bell stays */ }
}

// a change of one chat: its row in the list and, when it is open, its messages
/** The node's choice for a chat: its mode and the unix time it is silenced until (WIRE-CHAT-NOTIFY-1c). */
export async function chatNotifyState(ref) {
  const [own, mutedUntil] = await Promise.all([App.ChatNotify(ref), App.ChatMutedUntil(ref)]);
  let mode = own || 'all';
  if (mode === 'inherit') {
    // a channel follows its category, then its space ('*'); the nearest one that is set (CHANNEL-UNREAD-NOTIFY-1)
    const parent = ref.channel ? (get(channels).find((c) => c.id === ref.channel) || {}).parent : '';
    const above = [];
    if (parent) above.push(await App.ChatNotify({ ...ref, channel: parent }));
    above.push(await App.ChatNotify({ ...ref, channel: '*' }));
    mode = resolveMode(above);
  }
  return { mode, mutedUntil: mutedUntil || 0 };
}

/** A new message's sound, by the user's choice for the chat (WIRE-CHAT-NOTIFY-1c/1d); a node that does not answer keeps the sound. */
export async function playIfAllowed(ref, mention, open = false) {
  // a mention has its own sound; a message in the chat that is open is a short soft one, in another chat the full one
  const event = mention ? 'chat.mention' : open ? 'chat.receive.open' : 'chat.receive';
  try {
    const st = await chatNotifyState(ref);
    if (soundFor({ ...st, nowSec: Math.floor(Date.now() / 1000), mention })) playEvent(event, { quiet: inCall() });
  } catch (_) {
    playEvent(event, { quiet: inCall() });
  }
}

/** A reply in a thread the user follows: its sound follows the choice, as a mention would (WIRE-CHAT-NOTIFY-1d). */
export async function followedReplySound(ref, replies) {
  try {
    const following = (await App.ChatFollowing(ref)) || [];
    if (replies.some((m) => following.includes(m.thread))) await playIfAllowed(ref, true);
  } catch (_) { /* the follow list does not answer: no sound from it */ }
}

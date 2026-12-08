// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get, writable, derived } from 'svelte/store';
import { missedBook } from './missed.js';
import { callState } from '../services/call.service.js';
import { seen } from '../missed.js';

export const inCall = () => get(callState).inCall;

// Chats run on the core's conversation log (ChatList, ChatHistory, ChatSend… and the conv:change
// event): every chat, direct or group, is a list of messages that can be answered, commented,
// edited, deleted, reacted to and pinned. See echofog-core-oss/docs/design/conversation-log.md.

/** Conversations: { id ('d:<peer>' | 'g:<group>'), kind: 'direct' | 'group', groupKind ('group' | 'channel'), ref,
 *  name, peerId, pubKey, groupId, online, last (preview line), lastId, ts, unread, request (a stranger who wrote
 *  first), blocked, myRole, members, upgraded (the chat runs on the log), can (what I may do here, from the core:
 *  send, files, react, pin, manage, invite, call), readOnly (= !can.send) }. The core decides every right. */
export const chats = writable([]);
export const activeId = writable('');
// the chats the windows show (the chat list, the rail of spaces, the unread count): a space its owner
// deleted is an archive and leaves them, unless it is the one open
export const listedChats = derived([chats, activeId], ([$chats, $activeId]) => $chats.filter((c) => !c.closed || c.id === $activeId));
/** Group calls going on right now, by chat id ('g:<group>'): { callId, coordinator, from } */
export const activeGroupCalls = writable({});

/** The open group's channels and voice rooms (ChatChannels), and the channel shown ('' the main one). */
export const channels = writable([]);
export const activeChannel = writable('');
/** The open group's main channel settings (ChatMainChannel): { name, topic, readOnly, slowSecs, open, canSend }. */
export const mainChannel = writable({});
/** Who is in each voice room of the open group now (ChatVoiceRoster): { [channelId]: [peerId] }. A room
 *  whose read failed has no entry: its row keeps the list's own members. */
export const voiceRoster = writable({});
/** Messages of the open conversation, oldest first (see norm). Comments in threads are not here. */
export const messages = writable([]);
/** Whether the open conversation has older messages than those loaded. */
export const hasOlder = writable(false);
/** Pinned messages of the open conversation, most recently pinned first. */
export const pins = writable([]);
/** The open thread: { root (id), messages (oldest first) }, or null. */
export const thread = writable(null);
/** Messages answered by loaded ones that are not loaded themselves, by id (null: not there). */
export const quotes = writable({});
export const chatError = writable('');
/** A hint that is not an error, e.g. that members are offline and get the message later. */
export const chatNote = writable('');
/** Goes up whenever the member list or the roles of some group changed. */
export const membersVersion = writable(0);

/** The core's name for a chat. */
export const refOf = (conv) => (conv.kind === 'group' ? { kind: 'group', id: conv.groupId } : { kind: 'dm', id: conv.peerId });
export const chatIdOf = (ref) => (ref.kind === 'group' ? 'g:' : 'd:') + ref.id;

export function patch(id, fn) {
  chats.update((list) => list.map((c) => (c.id === id ? fn(c) : c)));
}

export const seeMissed = (peer) => missedBook.update((book) => seen(book, peer));

/** Whether the window is in front: messages read in a background window do not count as read. */
export const focused = writable(typeof document === 'undefined' || document.hasFocus());

export function nameOfPeer(peerId) {
  const c = get(chats).find((x) => x.peerId === peerId);
  return c ? c.name : (peerId || '').slice(0, 8);
}

export const openConv = () => get(chats).find((c) => c.id === get(activeId));
/** The core's name for the open chat's shown channel. */
export const openRef = (conv) => (get(activeChannel) ? { ...conv.ref, channel: get(activeChannel) } : conv.ref);

export function closeOpen() {
  activeId.set('');
  messages.set([]);
  hasOlder.set(false);
  pins.set([]);
  thread.set(null);
  quotes.set({});
  voiceRoster.set({});
}

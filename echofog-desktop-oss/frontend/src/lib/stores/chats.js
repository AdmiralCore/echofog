import { writable, get, derived } from 'svelte/store';
import { dropDrafts, reviveDrafts } from './drafts.js';
import { withEntryConsent } from './entryconsent.js';
import { messageThumb } from '../thumb.js';
import { App, on, errText } from '../api.js';
import { playEvent } from '../sounds.js';
import { soundFor, toggleBell, mutedWith, resolveMode } from '../notifychoices.js';
import { callState } from '../services/call.service.js';
import { ringIncoming, incomingCall, declineIncomingCall, convergeGroupCall, peerInfo } from './call.store.js';
import { tr, lang } from '../i18n/index.js';
import { contactName, albumLabel } from '../labels.js';
import { labelCardLinks } from '../linkcards.js';
import { clearTransfers, onGroupPost } from './files.js';
import { saved } from './saved.js';
import { reactionGate } from './feed.js';
import { clockText, parseVoice } from '../voice.js';
import { hasLookFile, withoutLookFiles } from '../look/grouplook.js';
import { nextState, resendHow } from '../delivery.js';
import { onPhone } from '../platform.js';
import { addMissed, seen, unseen } from '../missed.js';
import { missedBook, wipeMissed, forgetMissed } from './missed.js';
import { otherRoomSeen, followMove, otherRoomEnded } from './rooms.js';

// states after which a message of mine waits for nothing
const SETTLED = ['delivered', 'read', 'expired'];

const inCall = () => get(callState).inCall;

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

function setGroupCall(chatId, call) {
  activeGroupCalls.update((m) => {
    if (call) return { ...m, [chatId]: call };
    const { [chatId]: _, ...rest } = m;
    return rest;
  });
}

// the core forgets a call nobody announced for a while: ask it, so finished calls disappear
async function refreshGroupCalls() {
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
function saveMuted(next) {
  try { localStorage.setItem('echofog.muted', JSON.stringify([...next])); } catch (_) { /* private mode */ }
  muted.set(next);
}
// the node keeps the silence, and another device of the account may change it
async function mutedFromNode(id, ref) {
  try {
    const until = (await App.ChatMutedUntil(ref)) || 0;
    const next = mutedWith(get(muted), id, until, Math.floor(Date.now() / 1000));
    if (next !== get(muted)) saveMuted(next);
  } catch (_) { /* the node does not answer: the bell stays */ }
}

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

let listening = false;
let olderCursor = '';

const PAGE = 50;

/** The core's name for a chat. */
export const refOf = (conv) => (conv.kind === 'group' ? { kind: 'group', id: conv.groupId } : { kind: 'dm', id: conv.peerId });
const chatIdOf = (ref) => (ref.kind === 'group' ? 'g:' : 'd:') + ref.id;

// the furthest state each message of mine was reported in, for the messages the report beat to
// the screen (a fast confirmation comes before ChatSend returns)
const reported = new Map();
const reasons = new Map(); // id -> why it is stale or given up
function report(id, state, reason) {
  reported.set(id, nextState(reported.get(id) || '', state));
  if (reason) reasons.set(id, reason); else reasons.delete(id);
  for (const m of [reported, reasons]) if (m.size > 500) m.delete(m.keys().next().value);
}

/** A message as the screen shows it, from the core's ChatMessage. */
export function norm(m) {
  const call = m.kind === 'call';
  const state = m.mine ? nextState(m.state || '', reported.get(m.id) || '') : '';
  return {
    id: m.id,
    lamport: m.lamport || 0,
    mine: !!m.mine,
    sender: m.mine ? '' : m.author,
    text: call ? (m.mine ? tr('chats.outgoingCall') : tr('chats.incomingCall')) : m.text || '',
    system: call || m.kind === 'system',
    type: m.type || 0,
    ts: m.ts || 0,
    // the optional JSON block of the message (a drawing, docs/protocol/v2/doodles.md); empty when
    // there is none, and unknown blocks are left to the view to ignore
    meta: m.metadata || '',
    // the media of a group look rides as an attachment; it is not shown (see hasLookFile)
    lookFile: hasLookFile(m),
    file: m.deleted || !m.file ? null : {
      fid: m.file.id, name: m.file.name, size: m.file.size || 0, mime: m.file.mime || '',
      // a picture's thumbnail, sent with the message: the chat shows it before the file is fetched
      ...messageThumb(m.metadata || '', m.file),
    },
    can: m.can || {},
    state,
    reason: reasons.get(m.id) || m.reason || '',
    pending: !!state && !SETTLED.includes(state),
    failed: state === 'expired',
    replyTo: m.replyTo || '',
    thread: m.thread || '',
    mentions: m.deleted ? [] : m.mentions || [],
    mentionsAll: !m.deleted && !!m.mentionsAll,
    mentioned: !!m.mentioned,
    channel: m.channel || '',
    edited: !!m.edited,
    editedAt: m.editedAt || 0,
    deleted: !!m.deleted,
    withheld: !!m.withheld,
    pinned: !!m.pinned,
    reactions: m.reactions || [],
    // a poll with its totals as the core counted them (docs/protocol/v2/polls.md); null for any other message
    poll: m.deleted ? null : m.poll || null,
    replies: m.replies || 0,
    threadTitle: m.threadTitle || '',
  };
}

/** The line a chat list shows for a message. */
/** The messages the screens show: the attachment of a group look is not one of them. */
export const shown = withoutLookFiles;

const voiceLine = (v) => tr('chats.voice.preview', { t: clockText(v.dur) });
const linkLabel = (c) => (c.kind === 'device' ? tr('links.deviceLabel') : c.kind === 'group' ? tr('chats.invCard.group') : c.kind === 'contact' ? (c.name ? tr('chats.linkCard.contactNamed', { name: c.name }) : tr('chats.linkCard.contact')) : tr('chats.linkCard.join'));
export const preview = (m) => (!m ? '' : m.lookFile ? '' : m.deleted ? tr('chats.deletedMsg') : parseVoice(m) ? voiceLine(parseVoice(m)) : m.file ? tr('files.lastFile', { name: m.file.name }) : albumLabel(m, tr) || labelCardLinks(m.text, linkLabel));

// The core's order, oldest first: by Lamport clock; history from before the log (clock 0) by time;
// then by id, the larger first. Comments in a thread: by clock, then by id.
function before(a, b) {
  if (a.lamport !== b.lamport) return a.lamport - b.lamport;
  if (a.lamport === 0 && a.ts !== b.ts) return a.ts - b.ts;
  return a.id > b.id ? -1 : a.id < b.id ? 1 : 0;
}
function beforeInThread(a, b) {
  return a.lamport - b.lamport || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

const withState = (m, state) => ({ ...m, state, pending: !!state && !SETTLED.includes(state), failed: state === 'expired' });

// puts m in place in list (by id), or in order; one older than all of list belongs to a page not
// loaded yet when there is one, and is left out
function upsert(list, m, cmp, olderUnloaded) {
  const i = list.findIndex((x) => x.id === m.id);
  if (i >= 0) {
    const next = list.slice();
    next[i] = list[i].state && m.state ? withState({ ...m, reason: m.reason || list[i].reason }, nextState(list[i].state, m.state)) : m;
    return next;
  }
  if (olderUnloaded && list.length && cmp(m, list[0]) < 0) return list;
  let j = list.length;
  while (j > 0 && cmp(m, list[j - 1]) < 0) j--;
  return [...list.slice(0, j), m, ...list.slice(j)];
}

function patch(id, fn) {
  chats.update((list) => list.map((c) => (c.id === id ? fn(c) : c)));
}

/** A picture kept as base64 (a contact's), as an image address; '' without one. */
export function avatarSrc(b64) {
  if (!b64) return '';
  const type = b64.startsWith('/9j/') ? 'jpeg' : b64.startsWith('iVBOR') ? 'png' : b64.startsWith('R0lG') ? 'gif' : 'webp';
  return `data:image/${type};base64,${b64}`;
}

const seeMissed = (peer) => missedBook.update((book) => seen(book, peer));

// a chat-list row from the core's entry
function rowOf(d) {
  const can = d.can || {};
  const group = d.ref.kind === 'group';
  return {
    id: chatIdOf(d.ref), kind: group ? 'group' : 'direct', groupKind: d.kind === 'channel' ? 'channel' : 'group', ref: d.ref,
    rawName: d.name || '', name: (group ? d.name : contactName(d.name, tr)) || (group ? d.title : '') || d.ref.id.slice(0, 8), peerId: group ? '' : d.ref.id, pubKey: d.pubKey || '', groupId: group ? d.ref.id : '',
    online: !!d.online, lastSeen: d.lastSeen || 0, presenceHidden: !!d.hidesPresence, byLink: !!d.byLink, blocked: !!d.blocked, request: !!d.request, asks: !!d.asks, myRole: d.role || '', members: d.members || 0,
    avatar: avatarSrc(d.avatar),
    description: group ? d.description || '' : '',
    can, readOnly: !can.send,
    last: d.restoring ? tr('chats.restoring') : d.last ? preview(norm(d.last)) : '', lastId: d.last ? d.last.id : '', ts: d.lastTs || 0, unread: (d.unread || 0) + (group ? 0 : unseen(get(missedBook), d.ref.id)),
    upgraded: !!d.upgraded,
    pending: d.pending || '', pendingExpired: !!d.pendingExpired, requests: d.requests || 0, ended: d.ended || '',
    closed: !!d.closed,
  };
}

// the newest change seen per chat: one that lost a race to a newer one is stale
const revs = new Map();

export async function loadChats() {
  chatError.set('');
  try {
    const rows = await App.ChatList();
    chats.set((Array.isArray(rows) ? rows : []).map(rowOf));
    for (const c of get(chats)) mutedFromNode(c.id, c.ref);
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.loadMessages')));
  }
  listen();
}

// a change of one chat: its row in the list and, when it is open, its messages
/** The node's choice for a chat: its mode and the unix time it is silenced until (WIRE-CHAT-NOTIFY-1c). */
async function chatNotifyState(ref) {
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
async function playIfAllowed(ref, mention, open = false) {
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
async function followedReplySound(ref, replies) {
  try {
    const following = (await App.ChatFollowing(ref)) || [];
    if (replies.some((m) => following.includes(m.thread))) await playIfAllowed(ref, true);
  } catch (_) { /* the follow list does not answer: no sound from it */ }
}

async function changed(ev) {
  const id = chatIdOf(ev.ref);
  const d = ev.conversation;
  if (ev.rev) {
    if (ev.rev < (revs.get(id) || 0) && !(ev.messages || []).length) return;
    revs.set(id, Math.max(ev.rev, revs.get(id) || 0));
  }
  if (ev.prefs && !ev.ref.channel) await mutedFromNode(id, ev.ref);
  let row = get(chats).find((c) => c.id === id);
  const fresh = !row;
  if (fresh) {
    await loadChats(); // a stranger wrote first (a message request), or a group we just joined
    row = get(chats).find((c) => c.id === id);
    if (!row) return;
  }
  const msgs = shown((ev.messages || []).map(norm));
  const open = get(activeId) === id;
  const couldSend = row.can?.send;
  const arrived = d.last && !d.last.mine && (fresh || d.last.id !== row.lastId);
  if (arrived && !get(muted).has(id) && msgs.some((m) => m.id === d.last.id && !m.system)) {
    // the message's own flag says it names the user (WIRE-CHAT-NOTIFY-1d: there is no count on the conversation)
    playIfAllowed(ev.ref, !!d.last.mentioned, open && get(focused));
  }
  // a reply in a thread the user follows sounds too (WIRE-CHAT-NOTIFY-1d): follow is what the user asked for
  const replies = msgs.filter((m) => m.thread && !m.mine && !m.system && !(arrived && m.id === d.last.id));
  if (replies.length && !get(muted).has(id)) followedReplySound(ev.ref, replies);
  const line = rowOf(d);
  if (open && get(focused)) seeMissed(line.peerId);
  patch(id, (c) => ({ ...c, ...line, unread: open && get(focused) ? 0 : line.unread }));
  if (!open) return;
  if (ev.reload) {
    // the chat was computed again (who may do what changed): read it afresh
    await reloadOpen();
    return;
  }
  // we may write now, or no longer (let in by the group's log): the channels' rights follow
  if (row.kind === 'group' && rowOf(d).can?.send !== couldSend) loadChannels();

  const here = get(activeChannel);
  messages.update((list) => msgs.filter((m) => !m.thread && m.channel === here).reduce((l, m) => upsert(l, m, before, get(hasOlder)), list));
  // a change with no messages is one of the group's own (a channel made, renamed or set up)
  if (row.kind === 'group' && (!msgs.length || msgs.some((m) => m.channel) || here)) loadChannels();
  const th = get(thread);
  if (th) {
    const inThread = msgs.filter((m) => m.thread === th.root);
    if (inThread.length) thread.set({ ...th, messages: inThread.reduce((l, m) => upsert(l, m, beforeInThread, false), th.messages) });
  }
  // a comment, a rename or a deleted root changes the threads list
  if (get(threadsShown) && msgs.some((m) => m.thread || m.replies || m.threadTitle || get(threads).some((x) => x.id === m.id))) threadsSoon();
  const q = get(quotes);
  if (msgs.some((m) => m.id in q)) quotes.set({ ...q, ...Object.fromEntries(msgs.filter((m) => m.id in q).map((m) => [m.id, m])) });
  if (msgs.some((m) => m.pinned || get(pins).some((p) => p.id === m.id))) loadPins();
}

/** Whether the window is in front: messages read in a background window do not count as read. */
const focused = writable(typeof document === 'undefined' || document.hasFocus());
/** Tells the node whether the window is shown: it checks active groups only while it is. */
function tellWindow() {
  try {
    App.SetWindowOpen?.(document.visibilityState !== 'hidden')?.catch?.(() => {});
  } catch { /* no node yet: the next focus or change of visibility tells it */ }
}

if (typeof window !== 'undefined') {
  document.addEventListener('visibilitychange', tellWindow);
  window.addEventListener('focus', tellWindow);
  window.addEventListener('focus', () => focused.set(true));
  window.addEventListener('blur', () => focused.set(false));
}

function listen() {
  if (listening) return;
  listening = true;
  tellWindow(); // the node is up by now

  on('conv:change', (ev) => { if (ev && ev.ref) changed(ev); });

  // a connection to a contact came up or went away
  on('peer:state', (ev) => {
    if (ev && ev.peer_id) patch('d:' + ev.peer_id, (c) => ({ ...c, online: !!ev.online }));
  });

  // a message of ours moved on: handed to a relay, taken by the recipient's device, confirmed, or given up
  on('message:state', (ev) => {
    if (!ev || !ev.id) return;
    report(ev.id, ev.state, ev.reason);
    const set = (m) => (m.id === ev.id ? withState({ ...m, reason: ev.reason || '' }, nextState(m.state, ev.state)) : m);
    messages.update((list) => list.map(set));
    thread.update((th) => (th ? { ...th, messages: th.messages.map(set) } : th));
  });

  // an invitation that took too long to arrive (from a relay's mailbox): it does not ring
  on('call:missed', (ev) => {
    if (!ev) return;
    // a call that was taken back, or answered elsewhere, stops ringing
    if (get(incomingCall)?.callId === ev.callId) declineIncomingCall();
    const was = get(missedBook);
    const book = addMissed(was, ev);
    if (book === was) return;
    missedBook.set(book);
    const id = 'd:' + ev.from;
    if (get(activeId) === id && get(focused)) seeMissed(ev.from);
    else patch(id, (c) => ({ ...c, unread: (c.unread || 0) + 1 }));
    chatNote.set(tr('chats.note.missedFrom', { name: nameOfPeer(ev.from) }));
  });

  on('group:event', async (ev) => {
    if (!ev) return;
    const id = 'g:' + ev.groupId;
    switch (ev.kind) {
      case 'requests': // a request to join waits, or was decided
        membersVersion.update((n) => n + 1);
        await loadChats();
        if (ev.from) {
          // a new request: whoever may let members in hears of it, not only when the panel is open
          // a request to join needs a moderator: it counts as a mention, and the user's choice for the group decides (1d)
          if (!get(muted).has(id)) playIfAllowed({ kind: 'group', id: ev.groupId }, true);
          chatNote.set(tr('chats.note.request', { name: nameOfPeer(ev.from), title: ev.title || '' }));
        }
        break;
      case 'members':
      case 'added':
        await loadChats();
        membersVersion.update((n) => n + 1);
        break;
      case 'removed':
        dropDrafts('g:' + ev.groupId);
        if (get(activeId) === id) closeOpen();
        await loadChats();
        if (ev.reason === 'deleted') chatNote.set(ev.title ? tr('chats.note.deleted', { title: ev.title }) : tr('chats.note.groupDeleted'));
        break;
      case 'history':
        // earlier messages came in at once (joining a group): read the newest page again
        if (get(activeId) === id) await reload();
        break;
      case 'callother': // the voice channel we talk in has one more room
        otherRoomSeen(ev);
        break;
      case 'callmove': // the node has moved us into the common room
        if (await followMove(ev)) chatNote.set(tr('chats.note.movedRoom'));
        break;
      case 'callend':
        otherRoomEnded(ev.callId);
        if (ev.room) { if (get(activeId) === id) loadChannels(); break; } // a voice room's call
        if (get(activeGroupCalls)[id]?.callId === ev.callId) setGroupCall(id, null);
        // the call is over: if it was still ringing here, stop
        if (get(incomingCall)?.callId === ev.callId) {
          declineIncomingCall();
          chatNote.set(ev.title ? tr('chats.note.missedCall', { title: ev.title }) : tr('chats.note.missedCallGroup'));
        }
        break;
      case 'call':
        // somebody started a call in a group we are in
        setGroupCall(id, { callId: ev.callId, coordinator: ev.coordinator, from: ev.from });
        // already in a call of this group: merge the two instead of ringing
        if ((get(callState).inCall || get(callState).connecting) && get(peerInfo).chatId === id) {
          await convergeGroupCall(id, ev.callId, ev.coordinator);
          break;
        }
        ringIncoming({
          callId: ev.callId, coordinator: ev.coordinator, from: ev.from, chatId: id,
          alias: `${ev.title || tr('chats.groupFallback')}: ${nameOfPeer(ev.from)}`,
        });
        break;
      case 'callactive':
        if (ev.room) { if (get(activeId) === id) loadChannels(); break; } // a voice room: shown in the room's row
        // a call already under way that we had not heard of: show it, do not ring
        setGroupCall(id, { callId: ev.callId, coordinator: ev.coordinator, from: ev.from });
        await convergeGroupCall(id, ev.callId, ev.coordinator);
        break;
      default:
    }
  });

  refreshGroupCalls();
  setInterval(refreshGroupCalls, 20_000);
  setInterval(loadVoiceRoster, 20_000); // who came into or left a voice room of the open group
}

function nameOfPeer(peerId) {
  const c = get(chats).find((x) => x.peerId === peerId);
  return c ? c.name : (peerId || '').slice(0, 8);
}

const openConv = () => get(chats).find((c) => c.id === get(activeId));
/** The core's name for the open chat's shown channel. */
const openRef = (conv) => (get(activeChannel) ? { ...conv.ref, channel: get(activeChannel) } : conv.ref);

function closeOpen() {
  activeId.set('');
  messages.set([]);
  hasOlder.set(false);
  pins.set([]);
  thread.set(null);
  quotes.set({});
  voiceRoster.set({});
}

export async function openChat(id) {
  reviveDrafts(id);
  closeOpen();
  activeChannel.set('');
  channels.set([]);
  mainChannel.set({});
  activeId.set(id);
  chatNote.set('');
  if (id.startsWith('d:')) {
    const missed = unseen(get(missedBook), id.slice(2));
    seeMissed(id.slice(2));
    if (missed) patch(id, (c) => ({ ...c, unread: Math.max((c.unread || 0) - missed, 0) }));
  }
  await reload();
  loadPins();
  await loadChannels();
  // a group set to open on one of its channels
  const open = get(mainChannel).open;
  if (open && get(activeId) === id && !get(activeChannel)) openChannel(open);
}

/** Shows another channel of the open group ('' the main one). */
export async function openChannel(id) {
  if (get(activeChannel) === id) return;
  activeChannel.set(id);
  messages.set([]);
  hasOlder.set(false);
  thread.set(null);
  await reload();
}

/** Reads the open group's channels and voice rooms again (unread counts, calls going on). */
export async function loadChannels() {
  const conv = openConv();
  if (!conv || conv.kind !== 'group') return;
  try {
    const list = (await App.ChatChannels(conv.ref)) || [];
    if (get(activeId) !== conv.id) return;
    channels.set(list);
    if (get(activeChannel) && !list.some((c) => c.id === get(activeChannel) && !c.voice && !c.category)) openChannel(''); // removed
  } catch (_) { /* an older core: no channels */ }
  try {
    const main = (await App.ChatMainChannel(conv.ref)) || {};
    if (get(activeId) === conv.id) mainChannel.set(main);
  } catch (_) { /* an older core: no settings of the main channel */ }
  await loadVoiceRoster();
}

/** Reads who is in each voice room of the open group (the core's call book, never the log). */
export async function loadVoiceRoster() {
  const conv = openConv();
  if (!conv || conv.kind !== 'group') return;
  const next = {};
  await Promise.all(get(channels).filter((c) => c.voice && !c.category).map(async (ch) => {
    try {
      next[ch.id] = ((await App.ChatVoiceRoster(conv.ref, ch.id)) || []).map((m) => m.peerId);
    } catch (_) { /* an older core, or the room is gone: the list's own members stand */ }
  }));
  if (get(activeId) === conv.id) voiceRoster.set(next);
}

/** Changes the open group's main channel: { name, topic, readOnly, slowSecs, open }. */
export async function saveMainChannel(spec) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatMainChannelSave(conv.ref, { id: '', name: (spec.name || '').trim(), voice: false, topic: (spec.topic || '').trim(), readOnly: !!spec.readOnly,
      position: 0, parent: '', category: false, slowSecs: spec.slowSecs || 0, open: spec.open || '', overrides: spec.overrides || [] });
    await loadChannels();
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return false;
  }
}

/** Puts a channel, a room or the main channel ('') of the open group in a category ('' none). */
export async function placeChannel(id, parent) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatChannelPlace(conv.ref, id, parent || '');
    await loadChannels();
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return false;
  }
}

/** Turns the open group's default headings (text, voice) into categories: [textId, voiceId], or null. */
export async function setupCategories() {
  const conv = openConv();
  if (!conv) return null;
  try {
    const ids = await App.ChatCategoriesSetup(conv.ref, tr('chats.text'), tr('chats.voice'));
    await loadChannels();
    return ids;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return null;
  }
}

/** Creates a category of the open group: a heading its channels and rooms sit under. */
export async function createCategory(name) {
  const conv = openConv();
  if (!conv || !name.trim()) return null;
  try {
    const ch = await App.ChatChannelSave(conv.ref, { id: '', name: name.trim(), voice: false, topic: '', readOnly: false, position: 0, parent: '', category: true, slowSecs: 0, open: '' });
    await loadChannels();
    return ch;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return null;
  }
}

/** Creates a channel (or a voice room) in the open group, in a category (parent) or none; broadcast: a read-only feed of posts. */
export async function createChannel(name, voice, parent = '', broadcast = false) {
  const conv = openConv();
  if (!conv || !name.trim()) return null;
  try {
    const ch = await App.ChatChannelSave(conv.ref, { id: '', name: name.trim(), voice: !!voice, topic: '', readOnly: !!broadcast, broadcast: !!broadcast && !voice, position: 0, parent, category: false, slowSecs: 0, open: '' });
    await loadChannels();
    return ch;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return null;
  }
}

/** Changes a channel or a category of the open group: { id, name, topic, readOnly, position, parent, slowSecs, overrides }. */
export async function saveChannel(ch) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatChannelSave(conv.ref, { id: ch.id, name: ch.name.trim(), voice: !!ch.voice, topic: (ch.topic || '').trim(), readOnly: !!ch.readOnly || !!ch.broadcast, broadcast: !!ch.broadcast,
      position: ch.position || 0, parent: ch.parent || '', category: !!ch.category, slowSecs: ch.slowSecs || 0, open: '', overrides: ch.overrides || [] });
    await loadChannels();
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return false;
  }
}

/** Puts a channel at index among the channels of its kind. */
export async function moveChannel(id, index) {
  const conv = openConv();
  if (!conv) return;
  try {
    await App.ChatChannelMove(conv.ref, id, index);
    await loadChannels();
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
  }
}

/** The open channel's threads (messages with comments), the most recently active first. */
export const threads = writable([]);
/** Whether the threads list is on screen: a change that touches a thread reads it again. */
export const threadsShown = writable(false);
let threadsTimer = null;
function threadsSoon() {
  if (threadsTimer) return;
  threadsTimer = setTimeout(() => { threadsTimer = null; if (get(threadsShown)) loadThreads(); }, 250);
}
export async function loadThreads() {
  const conv = openConv();
  if (!conv) return;
  try {
    const list = shown(((await App.ChatThreads(openRef(conv))) || []).map(norm));
    if (get(activeId) === conv.id) threads.set(list);
  } catch (_) { threads.set([]); }
}

/** Names the thread under a message ('' clears the name). */
export async function setThreadTitle(rootId, title) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatThreadTitle(conv.ref, rootId, title);
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.threadTitle')));
    return false;
  }
}

/** Removes a channel of the open group. */
export async function removeChannel(id) {
  const conv = openConv();
  if (!conv) return;
  try {
    await App.ChatChannelRemove(conv.ref, id);
    if (get(activeChannel) === id) await openChannel('');
    await loadChannels();
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
  }
}

// the open chat read afresh: its newest page, its pins and its open thread
async function reloadOpen() {
  await reload();
  loadPins();
  loadChannels(); // what each channel lets us do
  const th = get(thread);
  if (th) openThread(th.root);
}

// the newest page of the open chat; a chat that waits to be let in has no history yet (the core answers "no such chat")
async function reload() {
  const conv = openConv();
  if (!conv || conv.pending) return;
  try {
    const page = await App.ChatHistory(openRef(conv), '', PAGE);
    if (get(activeId) !== conv.id) return;
    olderCursor = page.next || '';
    hasOlder.set(!!olderCursor);
    messages.set(shown((page.messages || []).map(norm)).reverse());
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.loadMessages')));
  }
}

let loadingOlder = false;
/** Loads the page before the oldest loaded message; false when there is none. */
export async function loadOlder() {
  const conv = openConv();
  if (!conv || conv.pending || !olderCursor || loadingOlder) return false;
  loadingOlder = true;
  try {
    const page = await App.ChatHistory(openRef(conv), olderCursor, PAGE);
    if (get(activeId) !== conv.id) return false;
    olderCursor = page.next || '';
    hasOlder.set(!!olderCursor);
    const older = shown((page.messages || []).map(norm)).reverse();
    messages.update((list) => [...older.filter((m) => !list.some((x) => x.id === m.id)), ...list]);
    return older.length > 0;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.loadMessages')));
    return false;
  } finally {
    loadingOlder = false;
  }
}

export async function loadPins() {
  const conv = openConv();
  if (!conv || conv.pending) return;
  try {
    const list = shown(((await App.ChatPins(conv.ref)) || []).map(norm));
    if (get(activeId) === conv.id) pins.set(list);
  } catch (_) { /* nothing pinned */ }
}

/** Fetches a message that a loaded one answers, when it is not loaded itself. */
export async function fetchQuote(id) {
  const conv = openConv();
  if (!conv || !id || id in get(quotes)) return;
  quotes.update((q) => ({ ...q, [id]: null }));
  try {
    const m = norm(await App.ChatMessage(conv.ref, id));
    if (get(activeId) === conv.id) quotes.update((q) => ({ ...q, [id]: m }));
  } catch (_) { /* not here (yet): shown as unavailable */ }
}

/** Opens the comments under a message. */
export async function openThread(rootId) {
  const conv = openConv();
  if (!conv) return;
  thread.set({ root: rootId, messages: [] });
  try {
    const page = await App.ChatThread(conv.ref, rootId, '', 200);
    const th = get(thread);
    if (th && th.root === rootId) thread.set({ ...th, messages: shown((page.messages || []).map(norm)).reduce((l, m) => upsert(l, m, beforeInThread, false), th.messages) });
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.loadMessages')));
  }
}
export const closeThread = () => thread.set(null);

/** Sends a message to the open chat: plain, an answer (replyTo) or a comment (threadRoot). The
 *  optional metadata is a JSON block the core validates and carries unchanged (a drawing). */
export async function send(text, { replyTo = '', threadRoot = '', metadata = '', mentions = [], mentionAll = false } = {}) {
  text = text.trim();
  const conv = openConv();
  if (!text || !conv) return false;
  chatError.set('');
  chatNote.set('');
  try {
    // answering a request accepts it: the stranger becomes a contact
    if (conv.kind === 'direct' && conv.request) await acceptRequest(conv, '');
    const m = norm(await App.ChatSend(openRef(conv), { text, replyTo, thread: threadRoot, metadata, mentions, mentionAll }));
    // shown at once; the core's change event follows with the same message
    if (get(activeId) === conv.id && m.id) {
      if (m.thread) thread.update((th) => (th && th.root === m.thread ? { ...th, messages: upsert(th.messages, m, beforeInThread, false) } : th));
      else messages.update((list) => upsert(list, m, before, false));
    }
    playEvent('chat.send', { quiet: inCall() });
    return true;
  } catch (err) {
    chatError.set(opError(err, 'chats.err.notSent'));
    return false;
  }
}

/** Sends a message that was given up once more, as a new one; the old one keeps its mark. */
export async function sendAgain(m) {
  const conv = openConv();
  const how = conv && resendHow(m, onPhone());
  if (how === 'text') {
    return send(m.text, { replyTo: m.replyTo, threadRoot: m.thread, metadata: m.meta, mentions: m.mentions, mentionAll: m.mentionsAll });
  }
  // the copy of the file on this device goes out anew (it carries the "forwarded from" mark)
  if (how === 'file') return op((ref) => App.ChatForward(ref, m.id, ref), 'chats.err.notSent');
  const voice = how === 'voice' && parseVoice(m);
  if (!voice) return false;
  const clip = await voiceClip(conv, m);
  if (!clip?.audio) {
    chatError.set(clip?.error || tr('chats.voice.noplay'));
    return false;
  }
  return sendVoice({ chat: conv.id, audio: clip.audio, levels: btoa(String.fromCharCode(...voice.wave)), replyTo: m.replyTo, thread: m.thread });
}

/** The chat open now: a recording is sent where it began. */
export const openChatId = () => get(activeId);

/** Sends a recording ({ audio, levels } in base64) to the chat it began in. */
export async function sendVoice({ chat, audio, levels, replyTo = '', thread: root = '' }) {
  const open = openConv();
  const conv = !chat || (open && open.id === chat) ? open : get(chats).find((c) => c.id === chat);
  if (!conv) return false;
  chatError.set('');
  try {
    if (conv.kind === 'direct' && conv.request) await acceptRequest(conv, '');
    const here = open && conv.id === open.id;
    const m = norm(await App.ChatSendVoice(here ? openRef(conv) : conv.ref, { audio, levels, replyTo, thread: root }));
    if (get(activeId) === conv.id && m.id) {
      if (m.thread) thread.update((th) => (th && th.root === m.thread ? { ...th, messages: upsert(th.messages, m, beforeInThread, false) } : th));
      else messages.update((list) => upsert(list, m, before, false));
    }
    playEvent('chat.send', { quiet: inCall() });
    return true;
  } catch (err) {
    chatError.set(opError(err, 'chats.err.notSent'));
    return false;
  }
}

/** The clip of a voice message: { audio } in base64, { fetching } while it comes, { failed }, or { error } in words. */
export async function voiceClip(conv, m) {
  try {
    return await App.ChatVoiceClip(m.channel ? { ...conv.ref, channel: m.channel } : conv.ref, m.id);
  } catch (err) {
    return { error: errText(err, tr('chats.voice.noplay')) };
  }
}

// the core's refusals in the user's words
function opError(err, fallback) {
  const s = errText(err, tr(fallback));
  if (/not every member/.test(s)) return tr('chats.err.needsUpgrade');
  if (/not allowed/.test(s)) return tr('chats.err.notAllowed');
  if (/bad event body/.test(s)) return tr('chats.err.badBody');
  const slow = /slow mode: you can write again in (\d+) s/.exec(s);
  if (slow) return tr('chats.slowWait', { t: slow[1] });
  return s;
}

async function op(fn, fallback) {
  const conv = openConv();
  if (!conv) return false;
  chatError.set('');
  try {
    await fn(conv.ref);
    return true;
  } catch (err) {
    chatError.set(opError(err, fallback));
    return false;
  }
}

export const editMessage = (id, text) => op((ref) => App.ChatEdit(ref, id, text.trim()), 'chats.err.notEdited');
export const deleteMessage = (id) => op((ref) => App.ChatDelete(ref, id), 'chats.err.notDeleted');
// one person's reactions are held to the combo frequency limit (docs/protocol/v2/combos.md §5):
// spam must not make the whole chat flicker, so the event is refused here and nothing is written
export const react = (id, emoji, on) => {
  if (!reactionGate(Date.now())) {
    chatError.set(tr('chats.err.reactTooFast'));
    return Promise.resolve(false);
  }
  return op((ref) => App.ChatReact(ref, id, emoji, on), 'chats.err.notReacted');
};
/** Sends a poll ({ question, options, multi }, already within the limits) to the open chat; '' when done, else why not. */
export async function sendPoll(poll, { replyTo = '', threadRoot = '' } = {}) {
  const conv = openConv();
  if (!conv || !poll) return tr('chats.err.notSent');
  chatError.set('');
  try {
    const m = norm(await App.ChatPollSend(openRef(conv), { ...poll, replyTo, thread: threadRoot }));
    if (get(activeId) === conv.id && m.id) {
      if (m.thread) thread.update((th) => (th && th.root === m.thread ? { ...th, messages: upsert(th.messages, m, beforeInThread, false) } : th));
      else messages.update((list) => upsert(list, m, before, false));
    }
    playEvent('chat.send', { quiet: inCall() });
    return '';
  } catch (err) {
    const why = opError(err, 'chats.err.notSent');
    chatError.set(why);
    return why;
  }
}
/** Sets my vote on a poll: the option numbers, none to withdraw. */
export const votePoll = (id, choices) => op((ref) => App.ChatPollVote(ref, id, choices), 'chats.poll.notVoted');
/** Closes a poll of mine. */
export const closePoll = (id) => op((ref) => App.ChatPollClose(ref, id), 'chats.poll.notClosed');
export const pinMessage = (id, on) => op((ref) => App.ChatPin(ref, id, on), 'chats.err.notPinned');

/** Forwards a message of the open chat to the chat `to`; '' when done, else why not, in the user's words. */
export async function forwardMessage(id, to) {
  const conv = openConv();
  if (!conv || !to) return tr('chats.err.notForwarded');
  chatError.set('');
  chatNote.set('');
  try {
    await App.ChatForward(openRef(conv), id, refOf(to));
    chatNote.set(tr('chats.forwardDone', { name: to.name }));
    return '';
  } catch (err) {
    return opError(err, 'chats.err.notForwarded');
  }
}

/** Records that the open chat was read up to message id. */
export async function markRead(id) {
  const conv = openConv();
  if (!conv || !id) return;
  patch(conv.id, (c) => ({ ...c, unread: 0 }));
  if (conv.kind === 'direct') seeMissed(conv.peerId);
  try { await App.ChatMarkRead(openRef(conv), id); } catch (_) { /* counted again next time */ }
  loadChannels();
}

// a file posted in a group shows like a message we sent (the log brings the message itself)
onGroupPost(async (_conv, m) => {
  if (m.queued > 0) chatNote.set(tr('chats.note.queued', { n: m.queued }));
  if (m.failed > 0) chatError.set(tr('chats.err.failed', { n: m.failed }));
  playEvent('chat.send', { quiet: inCall() });
});

/** Adds a contact from a pasted/scanned link or key; name overrides the one in the link. */
export async function addContact(key, name) {
  const c = await withEntryConsent(key, () => App.AddContactByKey(key, name));
  await loadChats();
  await openChat('d:' + c.peer_id);
}

export async function deleteContact(conv) {
  await App.DeleteContact(conv.peerId);
  forgetMissed(conv.peerId);
  dropDrafts(conv.id);
  closeOpen();
  await loadChats();
}

/** Makes the stranger behind a message request a contact. */
export async function acceptRequest(conv, name) {
  await App.AcceptMessageRequest(conv.peerId, (name || '').trim());
  patch(conv.id, (c) => ({ ...c, request: false, name: (name || '').trim() || c.name }));
  await loadChats(); // what may be done in the chat comes from the core: it opens now
}

/** Removes a request without blocking; the conversation goes until the stranger writes again. */
export async function dismissRequest(conv) {
  await App.DismissMessageRequest(conv.peerId);
  forgetMissed(conv.peerId);
  dropDrafts(conv.id);
  closeOpen();
  await loadChats();
}

/** Removes every message request at once. */
export async function dismissAllRequests() {
  await App.DismissAllMessageRequests();
  if (get(chats).find((c) => c.id === get(activeId))?.request) closeOpen();
  await loadChats();
}

/** Blocks a person: nothing from them arrives any more, and they are not told. */
export async function blockPeer(conv) {
  await App.BlockPeer(conv.peerId);
  forgetMissed(conv.peerId);
  await loadChats();
}

/** Blocks somebody who is no contact: the chat, a request as a rule, closes and leaves the list. */
export async function blockRequest(conv) {
  forgetMissed(conv.peerId);
  await App.BlockPeer(conv.peerId);
  closeOpen();
  await loadChats();
}

export async function unblockPeer(conv) {
  await App.UnblockPeer(conv.peerId);
  await loadChats();
}

export async function createGroup(title, kind) {
  const g = await App.CreateGroup(title, '', kind);
  await loadChats();
  await openChat('g:' + g.id);
  playEvent('invite.accepted');
}

export async function joinGroup(invite) {
  let g;
  try {
    g = await App.JoinGroup(invite.trim());
  } catch (e) {
    await loadChats(); // a refused join may leave a line that says why
    throw e;
  }
  await loadChats();
  await openChat('g:' + g.id);
}

export async function leaveGroup(conv) {
  await App.LeaveGroup(conv.groupId);
  dropDrafts(conv.id);
  closeOpen();
  await loadChats();
}

export function closeChats() {
  closeOpen();
  wipeMissed();
  chats.set([]);
  clearTransfers(); // another profile may log in next
  saved.set([]);
}

// a switch of the language says again what was worded when it was read: the rows, the lines of calls, the open chat
let spoken = '';
lang.subscribe((now) => {
  const was = spoken;
  spoken = now;
  if (!was || was === now || !listening) return;
  loadChats();
  if (get(activeId)) reloadOpen();
});

// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get } from 'svelte/store';
import { App, on } from '../api.js';
import { tr } from '../i18n/index.js';
import { nextState } from '../delivery.js';
import { missedBook } from './missed.js';
import { chatIdOf, chats, activeId, focused, seeMissed, patch, activeChannel, messages, hasOlder, thread, quotes, pins, chatNote, nameOfPeer, membersVersion, closeOpen, activeGroupCalls } from './chats-state.js';
import { shown, norm, upsert, before, beforeInThread, report, withState } from './chats-message.js';
import { reloadOpen, threadsShown, threads, threadsSoon, loadPins, reload } from './chats-open.js';
import { revs, loadChats, rowOf } from './chats-list.js';
import { dropDrafts } from './drafts.js';
import { callState } from '../services/call.service.js';
import { incomingCall, declineIncomingCall, peerInfo, convergeGroupCall, ringIncoming } from './call.store.js';
import { addMissed } from '../missed.js';
import { otherRoomSeen, followMove, otherRoomEnded } from './rooms.js';
import { mutedFromNode, muted, playIfAllowed, followedReplySound, setGroupCall, refreshGroupCalls } from './chats-notify.js';
import { loadChannels, loadVoiceRoster } from './chats-channels.js';

export let listening = false;

export async function changed(ev) {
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
/** Tells the node whether the window is shown: it checks active groups only while it is. */
export function tellWindow() {
  try {
    App.SetWindowOpen?.(document.visibilityState !== 'hidden')?.catch?.(() => {});
  } catch { /* no node yet: the next focus or change of visibility tells it */ }
}

export function listen() {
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

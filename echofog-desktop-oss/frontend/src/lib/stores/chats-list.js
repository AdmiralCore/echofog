// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get } from 'svelte/store';
import { App, errText } from '../api.js';
import { playEvent } from '../sounds.js';
import { tr } from '../i18n/index.js';
import { missedBook, forgetMissed } from './missed.js';
import { chatIdOf, chatError, chats, closeOpen, patch, activeId } from './chats-state.js';
import { avatarSrc, preview, norm } from './chats-message.js';
import { openChat } from './chats-open.js';
import { listen } from './chats-events.js';
import { dropDrafts } from './drafts.js';
import { unseen } from '../missed.js';
import { mutedFromNode } from './chats-notify.js';
import { withEntryConsent } from './entryconsent.js';
import { contactName } from '../labels.js';

// a chat-list row from the core's entry
export function rowOf(d) {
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
export const revs = new Map();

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

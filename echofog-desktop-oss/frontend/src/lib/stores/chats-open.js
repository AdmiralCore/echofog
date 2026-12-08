// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get, writable } from 'svelte/store';
import { App, errText } from '../api.js';
import { tr } from '../i18n/index.js';
import { missedBook } from './missed.js';
import { closeOpen, activeChannel, channels, mainChannel, activeId, chatNote, seeMissed, patch, openConv, openRef, chatError, thread, hasOlder, messages, pins, quotes } from './chats-state.js';
import { shown, norm, upsert, beforeInThread } from './chats-message.js';
import { reviveDrafts } from './drafts.js';
import { unseen } from '../missed.js';
import { loadChannels, openChannel } from './chats-channels.js';

export let olderCursor = '';

export const PAGE = 50;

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

/** The open channel's threads (messages with comments), the most recently active first. */
export const threads = writable([]);
/** Whether the threads list is on screen: a change that touches a thread reads it again. */
export const threadsShown = writable(false);
export let threadsTimer = null;
export function threadsSoon() {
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

// the open chat read afresh: its newest page, its pins and its open thread
export async function reloadOpen() {
  await reload();
  loadPins();
  loadChannels(); // what each channel lets us do
  const th = get(thread);
  if (th) openThread(th.root);
}

// the newest page of the open chat; a chat that waits to be let in has no history yet (the core answers "no such chat")
export async function reload() {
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

export let loadingOlder = false;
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

/** Records that the open chat was read up to message id. */
export async function markRead(id) {
  const conv = openConv();
  if (!conv || !id) return;
  patch(conv.id, (c) => ({ ...c, unread: 0 }));
  if (conv.kind === 'direct') seeMissed(conv.peerId);
  try { await App.ChatMarkRead(openRef(conv), id); } catch (_) { /* counted again next time */ }
  loadChannels();
}

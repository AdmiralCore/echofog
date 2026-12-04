// What is being written in each chat: the text, and the answer or the edit under way (E29-DRAFT-1). It survives
// switching to another chat and back; the text and the answer are also kept by the core in the profile's encrypted
// store, so they survive a restart (E29-DRAFT-1b). Nothing of them is put in the page's storage. An edit under way
// lives only in the window. Of an answered message only who wrote it and its ID are kept: no words of it, no
// attachment, no path.
import { writable } from 'svelte/store';

export const SAVE_MS = 500;
export const draftLines = writable({}); // chat id -> the first letters of its draft, for the list
export const draftsLoaded = writable(0); // goes up when the drafts of the profile have arrived from the core

const OLD_PREFIX = 'echofog.drafts.'; // where an earlier build kept them, in clear
const MAX = 200; // the core keeps no more
const LINE = 40;
const EMPTY = { text: '', replyTo: null, editing: null };

let owner = '';
let core = null; // { ChatDraftPut, ChatDrafts } of the profile's node
let turn = 0; // an answer of the core that comes after the window was wiped is of nobody
let loading = Promise.resolve();
let drafts = new Map(); // key: '<chat id>', '<chat id>/<channel>' or '<chat id>#<thread root>'
const dirty = new Set(); // keys changed since the last write
const gone = new Set(); // chats deleted or left: the field that is still closing must not bring a draft back
let timer = null;
let shown = '{}';

const chatOf = (key) => key.split(/[/#]/)[0];
const refOf = (id, sender, mine) => (id ? { id: String(id), sender: String(sender || ''), mine: !!mine, text: '' } : null);

/** Removes what an earlier build wrote in the page's storage. */
export function scrubOldDrafts(storage = globalThis.localStorage) {
  try {
    const keys = [];
    for (let i = 0; i < storage.length; i++) keys.push(storage.key(i));
    for (const k of keys) if (k && k.startsWith(OLD_PREFIX)) storage.removeItem(k);
  } catch (_) { /* no storage: nothing was written there either */ }
}

// what the core is told of a key; a draft that is gone, and an edit, are told as empty
function wire(key) {
  const d = drafts.get(key);
  if (!d || d.editing) return { key, text: '' };
  const r = d.replyTo;
  return { key, text: d.text, replyId: r?.id ? String(r.id) : '', replySender: String(r?.sender || ''), replyMine: !!r?.mine };
}

/** Writes what is waiting to be saved; resolves when the core has answered. */
export function flushDrafts() {
  if (timer !== null) clearTimeout(timer);
  timer = null;
  if (!owner || !core || !dirty.size) return Promise.resolve();
  // removals go first: a full store takes a new draft only after one left it
  const batch = [...dirty].map(wire).sort((a, b) => Number(!!(a.text || a.replyId)) - Number(!!(b.text || b.replyId)));
  dirty.clear();
  const to = core;
  // a refusal (a node just locked, a text too long) leaves the draft in the window
  return Promise.allSettled(batch.map(async (d) => to.ChatDraftPut(d)));
}

function changed(...keys) {
  for (const k of keys) dirty.add(k);
  publish();
  if (timer !== null) clearTimeout(timer);
  timer = setTimeout(flushDrafts, SAVE_MS);
}

function publish() {
  const lines = {};
  for (const [k, d] of drafts) {
    if (d.editing || k.includes('#')) continue; // a comment in a thread is not the chat's last line
    const chars = Array.from(d.text.replace(/\s+/g, ' ').trim());
    if (!chars.length) continue;
    const id = chatOf(k);
    if (k === id || !(id in lines)) lines[id] = chars.slice(0, LINE).join('') + (chars.length > LINE ? '…' : '');
  }
  const now = JSON.stringify(lines);
  if (now === shown) return;
  shown = now;
  draftLines.set(lines);
}

/** The window forgets every draft: the profile is locked, left or deleted. Nothing more is written. */
export function wipeDrafts() {
  if (timer !== null) clearTimeout(timer);
  timer = null;
  turn++;
  owner = '';
  core = null;
  drafts = new Map();
  dirty.clear();
  gone.clear();
  publish();
}

/**
 * Whose drafts these are, and the node that keeps them: reads them from the core. What waits to be written is written
 * before a lock or a logout (flushDrafts), never here: by now the node may be another profile's.
 */
export function useDrafts(profile, api) {
  const next = profile || '';
  if (next === owner) return loading;
  wipeDrafts();
  if (!next || !api) return Promise.resolve();
  owner = next;
  core = api;
  const mine = turn;
  loading = (async () => {
    let list;
    try {
      list = await api.ChatDrafts();
    } catch (_) {
      return; // no core to keep them (protocol 1): they stay in the window
    }
    if (mine !== turn) return;
    for (const d of list || []) {
      // what was typed while they were on the way is newer
      if (!d?.key || drafts.has(d.key) || dirty.has(d.key) || gone.has(chatOf(d.key))) continue;
      drafts.set(d.key, { text: d.text || '', replyTo: refOf(d.replyId, d.replySender, d.replyMine), editing: null });
    }
    publish();
    draftsLoaded.update((n) => n + 1);
  })();
  return loading;
}

/** The draft of a chat (or of a thread: key '<chat id>#<root id>'). */
export function draftOf(key) {
  return drafts.get(key) || EMPTY;
}

/** Keeps the draft of a chat; an empty one is forgotten. Only the text, the answer and the edit are taken. */
export function keepDraft(key, d) {
  if (!owner || !key || gone.has(chatOf(key))) return;
  const next = { text: d.text || '', replyTo: d.replyTo || null, editing: d.editing || null };
  const had = drafts.get(key);
  if (!next.text && !next.replyTo && !next.editing) {
    if (!had) return;
    drafts.delete(key);
    return changed(key);
  }
  if (had && had.text === next.text && had.replyTo === next.replyTo && had.editing === next.editing) return;
  drafts.set(key, next);
  if (drafts.size <= MAX) return changed(key);
  const oldest = drafts.keys().next().value;
  drafts.delete(oldest);
  changed(oldest, key);
}

/** A message went out of this chat's field: its draft goes, unless something else was written there since. */
export function sentDraft(key, text) {
  if (drafts.get(key)?.text === text) keepDraft(key, EMPTY);
}

/** A chat deleted or left: its drafts go, its channels' and threads' too (the core drops its own as well). */
export function dropDrafts(chatId) {
  if (!chatId) return;
  gone.add(chatId);
  const keys = [...drafts.keys()].filter((k) => chatOf(k) === chatId);
  for (const k of keys) drafts.delete(k);
  if (keys.length) changed(...keys);
}

/** The chat is opened (again): its drafts are kept as any other's. */
export function reviveDrafts(chatId) {
  gone.delete(chatId);
}

/** A profile was deleted, its database with it: nothing of it may stay or be written. */
export function forgetDrafts(profile) {
  if (profile && profile === owner) wipeDrafts();
}

scrubOldDrafts();
// a window closed within the half second still saves
globalThis.window?.addEventListener?.('pagehide', flushDrafts);

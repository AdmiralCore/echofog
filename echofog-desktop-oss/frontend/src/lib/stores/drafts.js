// What is being written in each chat: the text, and the answer or the edit under way (E29-DRAFT-1). It survives
// switching to another chat and back; the text and the answer are also saved in the page storage under the profile's
// own key, so they survive a restart. An edit under way lives only in the window. Of an answered message only who
// wrote it and its ID are saved: no words of it, no attachment, no path.
import { writable } from 'svelte/store';

export const SAVE_MS = 500;
export const draftLines = writable({}); // chat id -> the first letters of its draft, for the list

const PREFIX = 'echofog.drafts.'; // + the profile's name; traces.js knows it as a profile's own
const MAX = 200;
const LINE = 40;
const EMPTY = { text: '', replyTo: null, editing: null };

let owner = '';
let drafts = new Map(); // key: '<chat id>', '<chat id>/<channel>' or '<chat id>#<thread root>'
const gone = new Set(); // chats deleted or left: the field that is still closing must not bring a draft back
let timer = null;
let shown = '{}';

const chatOf = (key) => key.split(/[/#]/)[0];
const refOf = (m) => (m && m.id ? { id: String(m.id), sender: String(m.sender || ''), mine: !!m.mine, text: '' } : null);

function load(profile) {
  const out = new Map();
  if (!profile) return out;
  try {
    const saved = JSON.parse(localStorage.getItem(PREFIX + profile) || '{}');
    for (const [k, d] of Object.entries(saved)) {
      const text = typeof d?.text === 'string' ? d.text : '';
      const replyTo = refOf(d?.replyTo);
      if (text || replyTo) out.set(k, { text, replyTo, editing: null });
    }
  } catch (_) { /* nothing readable: start empty */ }
  return out;
}

/** Writes what is waiting to be saved. */
export function flushDrafts() {
  if (timer === null) return;
  clearTimeout(timer);
  timer = null;
  if (!owner) return;
  const out = {};
  for (const [k, d] of drafts) {
    if (!d.editing) out[k] = { text: d.text, replyTo: refOf(d.replyTo) };
  }
  try {
    if (Object.keys(out).length) localStorage.setItem(PREFIX + owner, JSON.stringify(out));
    else localStorage.removeItem(PREFIX + owner);
  } catch (_) { /* a full or refusing storage: the drafts stay in the window */ }
}

function changed() {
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

/** Whose drafts these are: switching writes what waits for the one before and reads the next one's. */
export function useDrafts(profile) {
  const next = profile || '';
  if (next === owner) return;
  flushDrafts();
  owner = next;
  drafts = load(owner);
  gone.clear();
  publish();
}

/** The draft of a chat (or of a thread: key '<chat id>#<root id>'). */
export function draftOf(key) {
  return drafts.get(key) || EMPTY;
}

/** Keeps the draft of a chat; an empty one is forgotten. Only the text, the answer and the edit are taken. */
export function keepDraft(key, d) {
  if (!key || gone.has(chatOf(key))) return;
  const next = { text: d.text || '', replyTo: d.replyTo || null, editing: d.editing || null };
  const had = drafts.get(key);
  if (!next.text && !next.replyTo && !next.editing) {
    if (!had) return;
    drafts.delete(key);
  } else {
    if (had && had.text === next.text && had.replyTo === next.replyTo && had.editing === next.editing) return;
    drafts.set(key, next);
    if (drafts.size > MAX) drafts.delete(drafts.keys().next().value);
  }
  changed();
}

/** A message went out of this chat's field: its draft goes, unless something else was written there since. */
export function sentDraft(key, text) {
  if (drafts.get(key)?.text === text) keepDraft(key, EMPTY);
}

/** A chat deleted or left: its drafts go, its channels' and threads' too. */
export function dropDrafts(chatId) {
  if (!chatId) return;
  gone.add(chatId);
  let any = false;
  for (const k of [...drafts.keys()]) if (chatOf(k) === chatId) any = drafts.delete(k);
  if (any) changed();
}

/** The chat is opened (again): its drafts are kept as any other's. */
export function reviveDrafts(chatId) {
  gone.delete(chatId);
}

/** A profile is being deleted: nothing of it may be written after this. */
export function forgetDrafts(profile) {
  if (!profile || profile !== owner) return;
  if (timer !== null) clearTimeout(timer);
  timer = null;
  owner = '';
  drafts = new Map();
  publish();
}

// a window closed within the half second still saves
globalThis.window?.addEventListener?.('pagehide', flushDrafts);

export const draftsLoaded = writable(0);
export function wipeDrafts() {}

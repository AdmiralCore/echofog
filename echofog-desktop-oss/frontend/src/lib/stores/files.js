import { writable, get } from 'svelte/store';
import { App, on, errText } from '../api.js';
import { tr } from '../i18n/index.js';
import { ask } from './dialog.js';
import { isV2 } from './protocol.js';
import { albumDraft, clearAlbums } from './album.js';
import { makesAlbum } from '../album.js';
import { onPhone } from '../platform.js';
import { playEvent } from '../sounds.js';

/**
 * File transfers by ID: { id, peer, dir: 'in'|'out', name, size, state, error, path, done, rate, stalled, created }.
 * A file posted in a group also has group; when we posted it, members (it was offered to),
 * delivered (have all of it) and fetching (are downloading it now).
 */
export const transfers = writable({});
/** The last thing that went wrong with a file, shown under the chat. */
export const fileError = writable('');

let listening = false;

function put(t) {
  if (!t || !t.id) return;
  // a transfer that has just finished has a sound: a file received, or ours delivered
  const before = get(transfers)[t.id];
  if (t.state === 'done' && before && before.state !== 'done') playEvent(t.dir === 'in' ? 'file.received' : 'file.sent');
  transfers.update((m) => ({ ...m, [t.id]: t }));
}

function listen() {
  if (listening) return;
  listening = true;
  on('file:transfer', put);
}

/** Loads the transfers with a contact (all of them for ''). */
export async function loadTransfers(peerId = '') {
  listen();
  try {
    const list = (await App.ListFileTransfers(peerId)) || [];
    transfers.update((m) => {
      const next = { ...m };
      for (const t of list) next[t.id] = t;
      return next;
    });
  } catch (_) { /* node not started */ }
}

async function act(fn) {
  fileError.set('');
  try {
    const r = await fn();
    if (r && r.id) put(r);
    return r;
  } catch (err) {
    fileError.set(errText(err, tr('files.err.generic')));
    return null;
  }
}

// what the chat does once a file is posted in a group (chats.js sets it: show the message)
let groupPosted = async () => {};
export function onGroupPost(fn) {
  groupPosted = fn;
}

// posts a file in a group: one message offers it to every member
function postInGroup(conv, send) {
  return act(async () => {
    const m = await send();
    if (!m || !m.file) return null; // the dialog was closed
    await groupPosted(conv, m);
    return refresh(m.file.id);
  });
}

const target = (conv) => (conv.kind === 'group' ? ['group', conv.groupId] : ['dm', conv.pubKey]);

/** Lets the user pick files and offers them to the contact, or posts them in the group: in a space, in
 *  the channel shown ('' the main one) or the thread under root. Protocol 1 and the phone pick one file. */
export async function pickAndSend(conv, channel = '', thread = '') {
  // the phone's host has its own dialog, of one file
  if (!get(isV2) || onPhone()) {
    return conv.kind === 'group'
      ? postInGroup(conv, () => App.PickAndSendGroupFile(conv.groupId, channel, thread))
      : act(() => App.PickAndSendFile(conv.pubKey));
  }
  return sendPicked(conv, await act(() => App.PickFiles(...target(conv))), channel, thread);
}

// sends chosen files by their tickets: 2 to 10 pictures and videos wait for the caption of an album, anything else goes
// file by file
async function sendPicked(conv, picked, channel, thread) {
  if (get(isV2) && makesAlbum(picked)) {
    albumDraft.set({ conv, files: picked, channel, thread });
    return;
  }
  for (const f of picked || []) {
    if (conv.kind === 'group') await postInGroup(conv, () => App.SendPickedGroupFile(conv.groupId, channel, thread, f.token));
    else await act(() => App.SendPickedFile(conv.pubKey, f.token));
  }
}

/** Sends the waiting album with its caption. */
export async function sendAlbum(caption) {
  const d = get(albumDraft);
  if (!d) return;
  albumDraft.set(null);
  await act(() => App.SendPickedAlbum(...target(d.conv), d.channel, d.thread, d.files.map((f) => f.token), caption.trim()));
}
/** Sends the files another app shared to the chat, one by one: the host names the next, copies it and asks. Returns how many
 *  went; it stops at the first that did not (no more, or the user said no). */
export async function sendShared(conv, count) {
  let sent = 0;
  for (let i = 0; i < count; i++) {
    const r = conv.kind === 'group'
      ? await postInGroup(conv, () => App.SendSharedGroupFile(conv.groupId, '', ''))
      : await act(() => App.SendSharedFile(conv.pubKey));
    if (!r) break;
    sent++;
  }
  return sent;
}

/** Offers files dropped on the chat (in a group, where pickAndSend posts). The window never sends a path: Go asks the
 *  user in its own dialog and hands back a one-time number per file (SEC-WV-1, app_filetickets.go); a no sends nothing. */
export async function sendPaths(conv, paths, channel = '', thread = '') {
  if (!paths?.length) return;
  // the dialog names the chat, and the numbers are good for this chat only
  const picked = await act(() => App.OfferDroppedFiles(...target(conv), paths));
  await sendPicked(conv, picked, channel, thread);
}
export const accept = (id) => act(() => App.AcceptFile(id));
export const decline = (id) => act(async () => { await App.DeclineFile(id); return refresh(id); });
export const cancel = (id) => act(async () => { await App.CancelFile(id); return refresh(id); });
export const showInFolder = (id) => act(() => App.ShowTransferFile(id));
/** Keeps a received file out of the media cache clean-up (or lets it go); the core answers with the changed transfer. */
export const pin = (id, on) => act(async () => { await App.PinFile(id, on); return refresh(id); });

/** Opens a received file; a file that runs a program opens only after the user confirms. */
export async function openFile(t) {
  let risky = false;
  try { risky = await App.IsRiskyFile(t.name); } catch (_) { /* old core: ask anyway below */ }
  if (risky && !(await ask({ message: tr('files.confirmRisky', { name: t.name }), danger: true }))) return;
  await act(() => App.OpenTransferFile(t.id, risky));
}

async function refresh(id) {
  const list = (await App.ListFileTransfers('')) || [];
  return list.find((t) => t.id === id) || null;
}

export function clearTransfers() {
  transfers.set({});
  clearAlbums();
}

// share of a transfer done, 0..1
export const progress = (t) => (t && t.size > 0 ? Math.min(1, t.done / t.size) : t && t.state === 'done' ? 1 : 0);

/** Seconds left at the current rate, or 0 when unknown. */
export function eta(t) {
  if (!t || !t.rate || t.state !== 'active') return 0;
  return Math.max(0, Math.round((t.size - t.done) / t.rate));
}

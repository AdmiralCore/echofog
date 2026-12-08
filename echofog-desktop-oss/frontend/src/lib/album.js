// Albums (docs/protocol/v2/album.md): the pure rules of the window. An album adds no field or frame to the protocol — in a group
// it is neighbouring file messages under one id in their metadata, in a direct chat one message that names its files.

import { parseVoice } from './voice.js';

export const MAX_ALBUM = 10;

const DRAWN = ['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp'];
const PICTURES = [...DRAWN, 'heic', 'avif'];
const VIDEOS = ['mp4', 'mov', 'webm', 'mkv', 'avi', 'm4v'];

const ext = (name) => (String(name || '').match(/\.([^.]+)$/)?.[1] || '').toLowerCase();

export const isMedia = (name) => PICTURES.includes(ext(name)) || VIDEOS.includes(ext(name));
export const isVideo = (name) => VIDEOS.includes(ext(name));
/** A picture the window draws itself; the rest opens with the system. */
export const isDrawn = (name) => DRAWN.includes(ext(name));

/** Do the files chosen at once make an album? */
export const makesAlbum = (files) => !!files && files.length >= 2 && files.length <= MAX_ALBUM && files.every((f) => isMedia(f.name));

function block(meta) {
  if (!meta || !meta.includes('"album"')) return null;
  try { return JSON.parse(meta)?.album || null; } catch (_) { return null; }
}

/** The tag of a file message of a group, or null when it is not one. */
export function groupTag(meta) {
  const a = block(meta);
  if (!a || typeof a.id !== 'string' || !/^[0-9a-f]{32}$/.test(a.id)) return null;
  if (!Number.isInteger(a.n) || a.n < 2 || a.n > MAX_ALBUM || !Number.isInteger(a.i) || a.i < 0 || a.i >= a.n) return null;
  return { id: a.id, i: a.i, n: a.n };
}

/** The block of the album message of a direct chat, or null when it is not one. */
export function dmTag(meta) {
  const a = block(meta);
  const f = a?.fids;
  if (!Array.isArray(f) || f.length < 2 || f.length > MAX_ALBUM || new Set(f).size !== f.length) return null;
  if (!f.every((x) => typeof x === 'string' && /^[0-9a-f]{32}$/.test(x))) return null;
  return { fids: f, nocap: a.nocap === true };
}

const sameAuthor = (a, b) => !!a.mine === !!b.mine && (a.sender || '') === (b.sender || '');

/**
 * The messages as the chat draws them: a run of neighbouring files of one album becomes the first of them with
 * `album: { items: [{ fid, name, size, msg }] }` and the caption as its text; the message of a direct chat gets its
 * grid. shownAs says under which message a hidden one is drawn.
 */
export function collapse(messages) {
  const list = [];
  const shownAs = {};
  let run = null; // { id, first, places: Map(i -> message), at }
  const close = () => {
    if (!run) return;
    const parts = [...run.places.entries()].sort((a, b) => a[0] - b[0]);
    const zero = run.places.get(0);
    const all = parts.map(([, m]) => m);
    list[run.at] = {
      ...run.first,
      ...sending(all),
      reactions: together(all),
      file: null,
      text: zero && zero.text !== zero.file.name ? zero.text : '',
      album: { direct: false, items: parts.map(([, m]) => ({ fid: m.file.fid, name: m.file.name, size: m.file.size, msg: m })) },
    };
    run = null;
  };
  for (const m of messages) {
    const tag = !m.deleted && m.file ? groupTag(m.meta) : null;
    if (tag) {
      if (run && run.id === tag.id && run.n === tag.n && sameAuthor(run.first, m) && !run.places.has(tag.i)) {
        run.places.set(tag.i, m);
        shownAs[m.id] = run.first.id;
        continue;
      }
      close();
      run = { id: tag.id, n: tag.n, first: m, places: new Map([[tag.i, m]]), at: list.length };
      list.push(m);
      continue;
    }
    // a deleted message of the author stays where it is; the album goes on past it
    if (run && m.deleted && sameAuthor(run.first, m)) { list.push(m); continue; }
    close();
    const direct = !m.deleted && !m.file ? dmTag(m.meta) : null;
    // without a caption the text is a line for clients that know no albums, until an edit writes one
    list.push(direct ? { ...m, text: direct.nocap && !m.edited ? '' : m.text, album: { direct: true, items: direct.fids.map((fid) => ({ fid, name: '', size: 0, msg: null })) } } : m);
  }
  close();
  return { list, shownAs };
}

/** The messages that make up m as the chat draws it: of an album of a group, every file of it by the same author among
 *  messages; of anything else, m alone. */
export function albumMessages(messages, m) {
  const tag = m.album && !m.album.direct ? groupTag(m.meta) : null;
  if (!tag) return [m];
  return messages.filter((x) => !x.deleted && x.file && sameAuthor(m, x) && groupTag(x.meta)?.id === tag.id);
}

/** How the grid is laid out for n files: the width of each tile in sixths of the grid. One fills it, two and four go
 *  in pairs, three is one large over two; from five on rows of three, with one large or two halves first. */
export function layout(n) {
  if (n === 1) return [6];
  if (n === 3) return [6, 3, 3];
  if (n === 2 || n === 4) return new Array(n).fill(3);
  const first = [[], [6], [3, 3]][n % 3];
  return [...first, ...new Array(n - first.length).fill(2)];
}

/** The place the viewer goes to, delta away from index among n. */
export const step = (index, delta, n) => Math.max(0, Math.min(n - 1, index + delta));

/**
 * The transfer behind a tile. In a direct chat only an offer of this chat and of the side of the message counts: a
 * message cannot point the grid at a file of somebody else.
 */
export function tileTransfer(transfers, item, m, conv) {
  const x = transfers[item.fid];
  if (!x || !m.album?.direct) return x || null;
  return !x.group && x.peer === conv.peerId && x.dir === (m.mine ? 'out' : 'in') ? x : null;
}

/** Is the file of a transfer on this computer? */
export const onDevice = (x) => !!x && (x.dir === 'out' ? !!x.path : x.state === 'done' && !x.cleared);

/** The messages a reaction put under m (on) or taken back from it goes to: what is taken back under an album is taken
 *  from the pictures that carry it. */
export function reactionTargets(m, emoji, on) {
  const carried = on ? null : (m.reactions || []).find((r) => r.emoji === emoji)?.on;
  return carried?.length ? carried : [m.id];
}

// the reactions under the pictures of an album as one row: a person counts once for an emoji
function together(parts) {
  const rows = new Map(); // emoji -> { by, count, on }
  for (const m of parts) {
    for (const r of m.reactions || []) {
      let row = rows.get(r.emoji);
      if (!row) rows.set(r.emoji, (row = { by: new Set(), count: 0, mine: false, on: [] }));
      for (const p of r.by || []) row.by.add(p);
      row.count = Math.max(row.count, r.count || 0);
      if (r.mine) { row.mine = true; row.on.push(m.id); }
    }
  }
  return [...rows].map(([emoji, r]) => ({ emoji, count: r.by.size || r.count, mine: r.mine, by: [...r.by], on: r.on }));
}

// how far the sending of an album got: as far as its picture that got least far
function sending(parts) {
  const bad = parts.find((m) => m.failed) || parts.find((m) => m.pending);
  return bad ? { state: bad.state, failed: !!bad.failed, pending: !!bad.pending } : {};
}

/** My last message the arrow up opens for editing, as the chat draws it. */
export const lastEditable = (messages) => collapse(messages).list.reverse().find((m) => m.can?.edit && !parseVoice(m)) || null; // the words of a voice message are not edited

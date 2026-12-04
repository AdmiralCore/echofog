// Albums (docs/protocol/v2/album.md): the pure rules of the window. An album adds nothing to the protocol — in a group
// it is neighbouring file messages under one id in their metadata, in a direct chat one message that names its files.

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
    list[run.at] = {
      ...run.first,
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
    close();
    const direct = !m.deleted && !m.file ? dmTag(m.meta) : null;
    list.push(direct ? { ...m, text: direct.nocap ? '' : m.text, album: { direct: true, items: direct.fids.map((fid) => ({ fid, name: '', size: 0, msg: null })) } } : m);
  }
  close();
  return { list, shownAs };
}

/** How the grid is laid out for n files, how many tiles it draws and how many it only counts. */
export function layout(n) {
  const kind = ['', 'one', 'two', 'three'][n] || 'four';
  const shown = Math.min(n, 4);
  return { kind, shown, more: n - shown };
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

/** The messages a reaction put under m (on) or taken back from it goes to. */
export const reactionTargets = (m, emoji, on) => [m.id];

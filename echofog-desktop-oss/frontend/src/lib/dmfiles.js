// The files of a direct chat stand among its messages: the offer of a file goes to the contact as a letter that the core
// keeps as a transfer, not as a message of the log, so the chat shows each transfer as a card of its own.

// a row as the screens read a message (stores/chats.js norm), without what the log would give it
const card = (x, peer) => ({
  id: 'xfer:' + x.id,
  lamport: 0,
  mine: x.dir === 'out',
  sender: x.dir === 'out' ? '' : peer,
  text: x.name || '',
  system: false,
  type: 4,
  ts: x.created || 0,
  meta: '',
  lookFile: false,
  file: { fid: x.id, name: x.name || '', size: x.size || 0, mime: x.mime || '' },
  can: {},
  state: '',
  reason: '',
  pending: false,
  failed: false,
  replyTo: '',
  thread: '',
  mentions: [],
  mentionsAll: false,
  mentioned: false,
  channel: '',
  edited: false,
  editedAt: 0,
  deleted: false,
  withheld: false,
  pinned: false,
  reactions: [],
  replies: 0,
  threadTitle: '',
  transfer: true,
});

/** The rows of the chat with peer with a card for each of its transfers, in time order. */
export function withFiles(rows, transfers, peer) {
  // what a message already shows: its file, and the pictures of its album
  const have = new Set(rows.flatMap((m) => [m.file?.fid, ...(m.album?.items || []).map((i) => i.fid)]).filter(Boolean));
  const out = rows.slice();
  const mine = Object.values(transfers || {})
    .filter((x) => x && x.peer === peer && !x.group && !x.voiceNote && !have.has(x.id))
    .sort((a, b) => (a.created || 0) - (b.created || 0));
  for (const x of mine) {
    const c = card(x, peer);
    let i = out.length;
    while (i > 0 && out[i - 1].ts > c.ts) i--;
    out.splice(i, 0, c);
  }
  return out;
}

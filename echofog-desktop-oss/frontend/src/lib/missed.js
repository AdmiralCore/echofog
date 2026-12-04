// The missed calls of the direct chats: a line in the chat and a count until it is opened (K9a).
// A book: { peer: { calls: [{ id, ts }], unseen } }.

const KEPT = 20; // lines of one chat

// the core of protocol 1 stamps a call in nanoseconds
const millis = (ts) => (ts > 1e14 ? Math.floor(ts / 1e6) : ts || Date.now());

/** The book with the missed call of a `call:missed` event; the same call is counted once. */
export function addMissed(book, ev) {
  if (!ev || !ev.from || !ev.callId) return book;
  const e = book[ev.from] || { calls: [], unseen: 0 };
  if (e.calls.some((c) => c.id === ev.callId)) return book;
  const calls = [...e.calls, { id: ev.callId, ts: millis(ev.timestamp) }].slice(-KEPT);
  return { ...book, [ev.from]: { calls, unseen: Math.min(e.unseen + 1, KEPT) } };
}

/** The book after the chat with peer was opened. */
export function seen(book, peer) {
  return unseen(book, peer) ? { ...book, [peer]: { ...book[peer], unseen: 0 } } : book;
}

export const unseen = (book, peer) => book[peer]?.unseen || 0;

/** The messages of the chat with peer with its missed calls among them, in time order. */
export function withMissed(messages, book, peer, text) {
  const calls = book[peer]?.calls;
  if (!calls || !calls.length) return messages;
  const out = messages.slice();
  for (const c of calls) {
    let i = out.length;
    while (i > 0 && out[i - 1].ts > c.ts) i--;
    out.splice(i, 0, { id: 'missed:' + c.id, system: true, mine: false, sender: '', text, ts: c.ts });
  }
  return out;
}

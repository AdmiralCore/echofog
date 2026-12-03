// Forwarding in the window (docs/protocol/v2/forward.md): the mark of a message, what may be passed on and
// where to. The core does the forwarding and decides every right.

const MAX_NAME = 64;

/** The name of the "forwarded from" mark in a message's metadata; '' without a valid one. */
export function parseForward(meta) {
  if (!meta || !meta.includes('"fwd"')) return '';
  try {
    const from = JSON.parse(meta)?.fwd?.from;
    if (typeof from !== 'string' || !from || [...from].length > MAX_NAME || /\p{Cc}/u.test(from)) return '';
    return from;
  } catch (_) {
    return '';
  }
}

/** Whether a message is offered for forwarding. */
export const canForward = (m) => !!m && !m.deleted && !m.withheld && !m.system && !(m.meta && m.meta.includes('"phone"'));

/** The chats a message (a file one when needFiles) may be forwarded to, narrowed by the name typed. */
export function forwardTargets(list, needFiles, query) {
  const q = (query || '').trim().toLowerCase();
  return list.filter((c) => !c.closed && !c.blocked && !c.request && !c.readOnly &&
    (!needFiles || c.can?.files !== false) && (!q || (c.name || '').toLowerCase().includes(q)));
}

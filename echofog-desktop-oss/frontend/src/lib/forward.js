// Forwarding in the window (docs/protocol/v2/forward.md): the mark of a message, what may be passed on and
// where to. The core does the forwarding and decides every right.

import { offers } from './platform.js';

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

/** Whether the metadata may travel: no move of a game, no voice message, of drawings only an original one. */
function metaTravels(meta) {
  let m;
  try {
    m = JSON.parse(meta);
  } catch (_) {
    return true; // the core decides
  }
  if (!m || typeof m !== 'object') return true;
  if ('phone' in m || 'voice' in m) return false;
  if (!('doodle' in m)) return true;
  const d = m.doodle;
  return !!d && typeof d === 'object' && !('ref' in d) && (d.layer ?? 0) === 0;
}

/** Whether a message is offered for forwarding. A file travels only from where files are held. */
export const canForward = (m) => !!m && !m.deleted && !m.withheld && !m.system && (!m.file || offers('files')) &&
  (!m.meta || metaTravels(m.meta));

/** The chats a message (a file one when needFiles) may be forwarded to, narrowed by the name typed. */
export function forwardTargets(list, needFiles, query) {
  const q = (query || '').trim().toLowerCase();
  return list.filter((c) => !c.closed && !c.blocked && !c.request && !c.readOnly &&
    (!needFiles || c.can?.files !== false) && (!q || (c.name || '').toLowerCase().includes(q)));
}

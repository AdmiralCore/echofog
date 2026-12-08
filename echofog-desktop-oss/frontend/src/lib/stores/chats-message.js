// A part of the chats store (chats.js), which is what the rest of the app imports.
import { tr } from '../i18n/index.js';
import { albumLabel } from '../labels.js';
import { clockText, parseVoice } from '../voice.js';
import { nextState } from '../delivery.js';
import { messageThumb } from '../thumb.js';
import { labelCardLinks } from '../linkcards.js';
import { hasLookFile, withoutLookFiles } from '../look/grouplook.js';

// states after which a message of mine waits for nothing
export const SETTLED = ['delivered', 'read', 'expired'];

// the furthest state each message of mine was reported in, for the messages the report beat to
// the screen (a fast confirmation comes before ChatSend returns)
export const reported = new Map();
export const reasons = new Map(); // id -> why it is stale or given up
export function report(id, state, reason) {
  reported.set(id, nextState(reported.get(id) || '', state));
  if (reason) reasons.set(id, reason); else reasons.delete(id);
  for (const m of [reported, reasons]) if (m.size > 500) m.delete(m.keys().next().value);
}

/** A message as the screen shows it, from the core's ChatMessage. */
export function norm(m) {
  const call = m.kind === 'call';
  const state = m.mine ? nextState(m.state || '', reported.get(m.id) || '') : '';
  return {
    id: m.id,
    lamport: m.lamport || 0,
    mine: !!m.mine,
    sender: m.mine ? '' : m.author,
    text: call ? (m.mine ? tr('chats.outgoingCall') : tr('chats.incomingCall')) : m.text || '',
    system: call || m.kind === 'system',
    type: m.type || 0,
    ts: m.ts || 0,
    // the optional JSON block of the message (a drawing, docs/protocol/v2/doodles.md); empty when
    // there is none, and unknown blocks are left to the view to ignore
    meta: m.metadata || '',
    // the media of a group look rides as an attachment; it is not shown (see hasLookFile)
    lookFile: hasLookFile(m),
    file: m.deleted || !m.file ? null : {
      fid: m.file.id, name: m.file.name, size: m.file.size || 0, mime: m.file.mime || '',
      // a picture's thumbnail, sent with the message: the chat shows it before the file is fetched
      ...messageThumb(m.metadata || '', m.file),
    },
    can: m.can || {},
    state,
    reason: reasons.get(m.id) || m.reason || '',
    pending: !!state && !SETTLED.includes(state),
    failed: state === 'expired',
    replyTo: m.replyTo || '',
    thread: m.thread || '',
    mentions: m.deleted ? [] : m.mentions || [],
    mentionsAll: !m.deleted && !!m.mentionsAll,
    mentioned: !!m.mentioned,
    channel: m.channel || '',
    edited: !!m.edited,
    editedAt: m.editedAt || 0,
    deleted: !!m.deleted,
    withheld: !!m.withheld,
    pinned: !!m.pinned,
    reactions: m.reactions || [],
    // a poll with its totals as the core counted them (docs/protocol/v2/polls.md); null for any other message
    poll: m.deleted ? null : m.poll || null,
    replies: m.replies || 0,
    threadTitle: m.threadTitle || '',
  };
}

/** The line a chat list shows for a message. */
/** The messages the screens show: the attachment of a group look is not one of them. */
export const shown = withoutLookFiles;

export const voiceLine = (v) => tr('chats.voice.preview', { t: clockText(v.dur) });
export const linkLabel = (c) => (c.kind === 'device' ? tr('links.deviceLabel') : c.kind === 'group' ? tr('chats.invCard.group') : c.kind === 'contact' ? (c.name ? tr('chats.linkCard.contactNamed', { name: c.name }) : tr('chats.linkCard.contact')) : tr('chats.linkCard.join'));
export const preview = (m) => (!m ? '' : m.lookFile ? '' : m.deleted ? tr('chats.deletedMsg') : parseVoice(m) ? voiceLine(parseVoice(m)) : m.file ? tr('files.lastFile', { name: m.file.name }) : albumLabel(m, tr) || labelCardLinks(m.text, linkLabel));

// The core's order, oldest first: by Lamport clock; history from before the log (clock 0) by time;
// then by id, the larger first. Comments in a thread: by clock, then by id.
export function before(a, b) {
  if (a.lamport !== b.lamport) return a.lamport - b.lamport;
  if (a.lamport === 0 && a.ts !== b.ts) return a.ts - b.ts;
  return a.id > b.id ? -1 : a.id < b.id ? 1 : 0;
}
export function beforeInThread(a, b) {
  return a.lamport - b.lamport || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

export const withState = (m, state) => ({ ...m, state, pending: !!state && !SETTLED.includes(state), failed: state === 'expired' });

// puts m in place in list (by id), or in order; one older than all of list belongs to a page not
// loaded yet when there is one, and is left out
export function upsert(list, m, cmp, olderUnloaded) {
  const i = list.findIndex((x) => x.id === m.id);
  if (i >= 0) {
    const next = list.slice();
    next[i] = list[i].state && m.state ? withState({ ...m, reason: m.reason || list[i].reason }, nextState(list[i].state, m.state)) : m;
    return next;
  }
  if (olderUnloaded && list.length && cmp(m, list[0]) < 0) return list;
  let j = list.length;
  while (j > 0 && cmp(m, list[j - 1]) < 0) j--;
  return [...list.slice(0, j), m, ...list.slice(j)];
}

/** A picture kept as base64 (a contact's), as an image address; '' without one. */
export function avatarSrc(b64) {
  if (!b64) return '';
  const type = b64.startsWith('/9j/') ? 'jpeg' : b64.startsWith('iVBOR') ? 'png' : b64.startsWith('R0lG') ? 'gif' : 'webp';
  return `data:image/${type};base64,${b64}`;
}

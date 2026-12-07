// How a message of ours travels and whether a contact is around, as the window shows it (K9a).

const MARKS = {
  waiting: { icon: 'clock', key: 'chats.dlv.queued' },
  offline: { icon: 'clock', key: 'chats.dlv.queued' },
  keys: { icon: 'clock', key: 'chats.st.keys', note: 'chats.note.keys' },
  awaiting: { icon: 'clock', key: 'chats.st.awaiting', note: 'chats.note.awaiting' },
  noroute: { icon: 'clock', key: 'chats.st.noroute' },
  relayed: { icon: 'check', key: 'chats.dlv.server' },
  sent: { icon: 'check', key: 'chats.st.sent', note: 'chats.note.sent' },
  delivered: { icon: 'checks', key: 'chats.dlv.delivered' },
  read: { icon: 'checks', key: 'chats.st.read' },
  stale: { icon: 'alert', key: 'chats.dlv.stale' },
};

// the reasons the core gives (internal/v2/chat), each with a text of ours
const WHY = {
  'the recipient was not found': 'chats.why.notFound',
  'no mailbox address of the recipient': 'chats.why.noMailbox',
  'the recipient refused it': 'chats.why.refused',
  'the message is too large': 'chats.why.tooLarge',
  'the address of the recipient is stale': 'chats.why.stale',
};

// why a letter still waits: what the core's reason holds, and our line for it (some of the codes come
// from parts of the core that are not in yet)
const WAITS = [
  ['no forwarding relay', 'chats.wait.noRelay'],
  ['relay-required', 'chats.wait.needRelay'],
  ['relay unreachable', 'chats.wait.relayDown'],
  ['the recipient was not found', 'chats.wait.notFound'],
  ['no mailbox address', 'chats.wait.noBox'],
  ['no mailbox queue', 'chats.wait.noBox'],
  ['key of the mailbox relay is not known', 'chats.wait.noBox'],
  ['anchor is not known', 'chats.wait.noBox'],
  ['no-own-device-card', 'chats.wait.ownDevice'],
  ['device is removed', 'chats.wait.revoked'],
  ['device-revoked', 'chats.wait.revoked'],
  ['single-hop-mail', 'chats.wait.oneHop'],
  ['mailbox-paused', 'chats.wait.paused'],
  ['entry-needs-consent', 'chats.wait.entry', 'entry'],
];
const WAITING = ['waiting', 'offline', 'noroute'];

/** What the mark and the line of a state of an own message are; `params.why` is itself a text key. */
export function deliveryView(state, reason = '') {
  if (state === 'expired' || state === 'notSent') {
    return { icon: 'alert', key: 'chats.dlv.failed', params: { why: WHY[reason] || 'chats.why.other' }, error: true };
  }
  // the core tells a mailbox that takes nothing as it tells an old address: the letter waits and is not taken
  if (state === 'stale' && reason === 'the mailbox of the recipient is unavailable') {
    return { icon: 'alert', key: 'chats.dlv.boxDown', note: 'chats.dlv.boxDown' };
  }
  const v = MARKS[state] || MARKS.waiting;
  const wait = reason && WAITING.includes(state) && WAITS.find(([part]) => reason.includes(part));
  if (wait) return { ...v, note: wait[1], action: wait[2] };
  return { ...v, note: v.note || v.key };
}

// How far a message of mine got. A state never goes back: the events can cross (a retry that went
// out as the confirmation came in, or ChatSend's answer arriving after the confirmation).
const REACHED = { keys: 1, awaiting: 1, offline: 1, relayed: 2, stale: 2, sent: 3, delivered: 4, read: 5, expired: 6 };

/** The state a message of ours has after the report of another one. */
export function nextState(cur, next) {
  // a stale address is not a step on the way: it comes and goes until the message arrives or is given up
  if (cur === 'stale' && next) return next;
  return (REACHED[next] || 0) >= (REACHED[cur] || 0) ? next : cur;
}

// a letter that reached a relay this lately means "around" (v3 §10)
const AROUND_MS = 2 * 60_000;

/** What the window says about whether a contact is around; null: nothing (only a mutual contact is told of). */
export function presenceView(conv, now = Date.now()) {
  if (!conv || conv.kind !== 'direct' || conv.request || conv.asks || conv.blocked) return null;
  const say = (on, key, params = {}) => ({ on, key, params });
  if (conv.presenceHidden) return say(false, 'chats.presence.hidden');
  const ago = conv.lastSeen ? now - conv.lastSeen : -1;
  if (conv.online || (conv.lastSeen && ago <= AROUND_MS)) return say(true, 'chats.presence.online');
  if (conv.lastSeen) return say(false, 'chats.presence.seen', { n: Math.floor(ago / 60_000) });
  return say(false, 'common.offline');
}

/** How a message that was given up can be sent again; null: it cannot. */
export function resendHow(m, phone = false) {
  if (!m || !m.mine || !m.failed || m.deleted || m.withheld || m.system) return null;
  const meta = m.meta || '';
  if (meta.includes('"phone"')) return null; // a move of a game is not repeated
  if (meta.includes('"voice"')) return 'voice';
  if (m.album && !m.album.direct) return null; // the caption alone would lose the files
  if (m.file) return phone ? null : 'file'; // the phone cannot pass a file on yet
  return m.text ? 'text' : null;
}

/** The words of a state of an own message ('key' for the mark, 'note' for the line under it). */
export function deliveryText(tt, state, reason = '', field = 'key') {
  const v = deliveryView(state, reason);
  return tt((field === 'note' && v.note) || v.key, v.params ? { why: tt(v.params.why) } : undefined);
}

// The pure part of the chat notification choices (WIRE-CHAT-NOTIFY-1): no calls, no app imports, so it can be tested.

/** The three modes the core names: everything, mentions only, nothing. */
export const NOTIFY_MODES = ['all', 'mentions', 'none'];

/** The mute choices: an hour, eight hours, and until turned back on. */
export const MUTE_CHOICES = ['1h', '8h', 'on'];

const HOUR = 3600;

/** The longest silence the core gives a chat is 365 days (app/chatlocal.go maxMute); the bell stays a day inside it. */
export const BELL_MUTE_SECS = 364 * 24 * HOUR;

/** The bell of a contact card: silenced is a year ahead of `nowSec`, never past the core's limit; off clears it. */
export function bellMuteUntil(on, nowSec) {
  return on ? nowSec + BELL_MUTE_SECS : 0;
}

/**
 * Flips the bell of a chat: the node is told first (`call(ref, until)`), and the set of silenced chats changes only
 * when it accepted; a refusal is thrown, so the button stays as it was. Without a ref only the window is told.
 */
export async function toggleBell(set, id, ref, call, nowSec) {
  const next = new Set(set);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  if (ref) await call(ref, bellMuteUntil(next.has(id), nowSec));
  return next;
}

/** The set of silenced chats after the node said how long `id` is silenced; the same set when nothing changes. */
export function mutedWith(set, id, until, nowSec) {
  const on = until > nowSec;
  if (set.has(id) === on) return set;
  const next = new Set(set);
  if (on) next.add(id);
  else next.delete(id);
  return next;
}

/** The unix time a mute choice runs to, from `nowSec`; 0 turns the sound back on (or an unknown choice). */
export function muteUntilFor(choice, nowSec) {
  if (choice === '1h') return nowSec + HOUR;
  if (choice === '8h') return nowSec + 8 * HOUR;
  return 0;
}

/** Whether a thread (by its root message) is among the roots a chat follows (the node's list); false without one. */
export function threadFollowed(list, root) {
  return Array.isArray(list) && !!root && list.includes(root);
}

/**
 * Whether a new message makes a sound (WIRE-CHAT-NOTIFY-1c): not while the chat is silenced until a unix time, not
 * when its choice is nothing, and with mentions only only when a mention waits. One rule for every arrival.
 */
export function soundFor({ mode, mutedUntil, nowSec, mention }) {
  if (mutedUntil && mutedUntil > nowSec) return false;
  if (mode === 'none') return false;
  if (mode === 'mentions') return !!mention;
  return true;
}

/** The choices of a channel, a category or a space: the rule of the one above, or one of its own (CHANNEL-UNREAD-NOTIFY-1). */
export const SCOPE_MODES = ['inherit', ...NOTIFY_MODES];

const capped = (n) => (n > 99 ? '99+' : String(n));

/** The two badges of a channel or a space: the unread count "N" and the mentions "@N", each empty when there is none. */
export function badgeLabels(unread, mentions) {
  return { n: unread > 0 ? capped(unread) : '', at: mentions > 0 ? '@' + capped(mentions) : '' };
}

/** The rule a channel lives by: the nearest of [channel, category, space] that is set (not inherit, not empty), else all. */
export function resolveMode(modes) {
  for (const m of modes || []) if (NOTIFY_MODES.includes(m)) return m;
  return 'all';
}

// The pure part of the chat notification choices (WIRE-CHAT-NOTIFY-1): no calls, no app imports, so it can be tested.

/** The three modes the core names: everything, mentions only, nothing. */
export const NOTIFY_MODES = ['all', 'mentions', 'none'];

/** The mute choices: an hour, eight hours, and until turned back on. */
export const MUTE_CHOICES = ['1h', '8h', 'on'];

const HOUR = 3600;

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

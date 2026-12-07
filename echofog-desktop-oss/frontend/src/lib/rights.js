// Rights the window reads from the core's answers (UI-POLISH-2).

const NO_RIGHT = /не хватает прав|в тайм-ауте|in a time-out|no right|permission denied/i;

/** Whether an error from the core says the person may not do it: an expected refusal, not a fault. */
export function isNoRightError(err) {
  return NO_RIGHT.test(String(err?.message ?? err ?? ''));
}

/** Whether a group's members list says this person may list its banned accounts. The core gives
 *  each other member canBan: true only to those who may ban. */
export function mayListBans(members) {
  return Array.isArray(members) && members.some((m) => m && m.canBan);
}

/**
 * Whether the person may open a space's banned list (UI-POLISH-2b): the owner, a manager, or anyone the
 * members list shows as able to ban. The core answers "no right" to the rest (debug, not an error).
 */
export function mayOpenBans(conv = {}, members = []) {
  if (conv.myRole === 'owner') return true;
  if (conv.can && conv.can.manage) return true;
  return mayListBans(members);
}

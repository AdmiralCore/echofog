// What the window says while there is no connection: with entry nodes at hand the app is still
// dialing them, without any the person has to bring a link.

/** How long "Connecting…" lasts, and how long a profile without entries stays quiet. */
export const ENTRY_WAIT_MS = 20000;

/** Whether protocol 2 has an entry node to dial: an enabled listed one, an own one or one from a link. */
export function hasEntries(st) {
  if (!st || st.protocol !== 2) return false;
  return (st.builtIn || []).some((n) => n.enabled) || (st.custom || []).length > 0;
}

/** '' (nothing to say) | 'connecting' | 'unanswered' | 'offline' */
export function entryBanner(online, offlineFor, st) {
  if (online) return '';
  const late = offlineFor > ENTRY_WAIT_MS;
  if (hasEntries(st)) return late ? 'unanswered' : 'connecting';
  return late ? 'offline' : '';
}

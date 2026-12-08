// First step of a fresh profile: there are no built-in entry nodes, so the way in is a link or an invitation.
// Shown while the profile has no chats and no connected peers, until the user skips it.
export function needsFirstLink(chats, net, skipped) {
  if (skipped) return false;
  if (chats && chats.length > 0) return false;
  if (net && net.peerCount > 0) return false;
  return true;
}

const KEY = 'ef.firstLinkSkipped';
export function firstLinkSkipped() {
  try { return localStorage.getItem(KEY) === '1'; } catch (_) { return false; }
}
export function skipFirstLink() {
  try { localStorage.setItem(KEY, '1'); } catch (_) { /* the step just comes back next start */ }
}

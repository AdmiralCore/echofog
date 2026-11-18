// The rules of the nearby-contacts screens (auto-lan.md section 8), apart from the core calls so a test can run them.
// `l` is the state the core reports: { mode, state, locked, nearby }.

/** Is the switch usable: not locked by the anonymous or the strict mode, and the core has the feature. */
export function lanAvailable(l) {
  return !!l && l.state !== 'unavailable' && !l.locked && l.state !== 'locked';
}

/** The switch shows on when the saved choice is not "off" and nothing locks it. */
export function lanChecked(l) {
  return lanAvailable(l) && l.mode !== 'off';
}

/** Is this contact seen on the local network now. */
export function isNearby(l, peerId) {
  return !!peerId && !!l && Array.isArray(l.nearby) && l.nearby.includes(String(peerId).toLowerCase());
}

/** The status of a contact: 'lan' (connected, and it is on this network), 'near' (seen, not connected), or ''. */
export function nearKind(l, peerId, online) {
  if (!isNearby(l, peerId)) return '';
  return online ? 'lan' : 'near';
}

/** The banner "no internet, only contacts nearby work": the feature is on and no live session goes to a device
 *  outside this network (`outside` is 0: a session with a friend nearby is not a way out), and it stayed so for
 *  `graceMs` (a start is not an outage). */
export function lanBanner(l, quietMs, graceMs = 5000) {
  return !!l && l.state === 'on' && !(l.outside > 0) && quietMs >= graceMs;
}


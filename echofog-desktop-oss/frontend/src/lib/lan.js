// The rules of the nearby-contacts screens (auto-lan.md section 8), apart from the core calls so a test can run them.
// `l` is the state the core reports: { mode, state, locked, network, nearby }.

/** Is the switch usable: not locked by the anonymous or the strict mode, and the core has the feature. */
export function lanAvailable(l) {
  return !!l && l.state !== 'unavailable' && !l.locked && l.state !== 'locked';
}

/** Can the switch be flipped: the network can be told apart from others (or the choice is "everywhere"). */
export function lanMarkable(l) {
  return lanAvailable(l) && (!!l.network || l.mode === 'on');
}

/** The switch shows on when this network is marked as one's own (or the choice is "everywhere") and nothing
 *  locks it. */
export function lanChecked(l) {
  return lanAvailable(l) && (l.mode === 'on' || (l.mode !== 'off' && l.network === 'own'));
}

/** Is this contact seen on the local network now. */
export function isNearby(l, peerId) {
  return !!peerId && !!l && Array.isArray(l.nearby) && l.nearby.includes(String(peerId).toLowerCase());
}

/** The status of a contact: 'lan' (the path in use goes over this network), 'near' (seen, not connected), or ''
 *  (connected another way: the ordinary status says it). */
export function nearKind(l, peerId, online) {
  if (!peerId || !l) return '';
  if (online && Array.isArray(l.overLan) && l.overLan.includes(String(peerId).toLowerCase())) return 'lan';
  return !online && isNearby(l, peerId) ? 'near' : '';
}

/** The banner "no internet, only contacts nearby work": the feature is on and no live session goes to a device
 *  outside this network (`outside` is 0: a session with a friend nearby is not a way out), and it stayed so for
 *  `graceMs` (a start is not an outage). */
export function lanBanner(l, quietMs, graceMs = 5000) {
  return !!l && l.state === 'on' && !(l.outside > 0) && quietMs >= graceMs;
}


// What the call's relay badge and panel say for the path the core reports (GetCallPath, see
// core-oss pkg/api/node/callpath.go): the reason codes come from there.

/** reasons the relay is used on purpose: said plainly, with no advice */
export const CHOSEN = ['anonymous', 'proxy', 'settings', 'guard'];

// the steps that help, in order; none where the relay is chosen, where the fix is on the other
// side, or while a direct link is still being looked for
const FIXES = {
  cgnat: ['white', 'relay'],
  router: ['upnp', 'forward', 'cgnatNote'],
};

export const fixesFor = (reason) => FIXES[reason] || [];
export const chosen = (reason) => CHOSEN.includes(reason);

/** The kind of path the panel shows: a relay, a direct link, a mixed group where only a part of the
 *  path is known, or none yet.
 *  "not relayed" alone is not "direct": the core reports a member as "none" while the path is
 *  still being found (call_route=relay before the relay is up, or a direct route without a link).
 *  A group where one member is direct and another has no link yet is not direct either: part of
 *  the path is unknown. */
export function pathKind(path) {
  if (path.relayed) return 'relay';
  const links = path.members.map((m) => m.link);
  if (links.length && links.every((l) => l === 'direct')) return 'direct';
  if (links.includes('direct')) return 'mixed';
  return 'unknown';
}

/** The badge: hidden (null) unless somebody is reached through a relay, or the whole call is direct. */
export function badgeOf(path) {
  if (!path?.inCall) return null;
  if (!path.relayed) {
    // shown too, calm: people see the call is direct, and the relays are one click away
    return pathKind(path) === 'direct' ? { key: 'callpath.badgeDirect', params: {}, warn: false, direct: true } : null;
  }
  const total = path.members.length;
  const warn = !!path.hurts;
  if (total > 1) return { key: 'callpath.badgeGroup', params: { n: path.relayed, total }, warn };
  if (path.reason === 'anonymous') return { key: 'callpath.badgeAnon', params: {}, warn };
  if (path.reason === 'settings' || path.reason === 'proxy') return { key: 'callpath.badgeChosen', params: {}, warn };
  if (path.pingMs) return { key: 'callpath.badgePing', params: { ms: path.pingMs }, warn };
  return { key: 'callpath.badge', params: {}, warn };
}

/** The panel's heading. */
export function titleOf(path) {
  const kind = pathKind(path);
  if (kind === 'relay') return { key: 'callpath.title', params: {} };
  if (kind === 'direct') return { key: 'callpath.titleDirect', params: {} };
  if (kind === 'mixed') return { key: 'callpath.titleMixed', params: {} };
  return { key: 'callpath.titleUnknown', params: {} };
}

/** The panel's first line. */
export function leadOf(path) {
  const kind = pathKind(path);
  if (kind === 'direct') return { key: 'callpath.lead.direct', params: {} };
  if (kind === 'mixed') return { key: 'callpath.lead.mixed', params: {} };
  if (kind === 'unknown') return { key: 'callpath.lead.unknown', params: {} };
  if (path.members.length > 1) return { key: 'callpath.lead.group', params: { n: path.relayed, total: path.members.length } };
  if (chosen(path.reason)) return { key: 'callpath.lead.chosen', params: {} };
  if (path.reason === 'trying') return { key: 'callpath.lead.trying', params: {} };
  if (path.reason === 'nodirect') return { key: 'callpath.lead.nodirect', params: {} };
  return { key: 'callpath.lead.failed', params: {} };
}

/** This side's NAT, as one of the callpath.nat.* words. */
export function mySide(path) {
  if (path.carrierNat) return 'cgnat';
  if (path.mapped) return 'mapped';
  return ['public', 'cone', 'symmetric'].includes(path.nat) ? path.nat : 'unknown';
}

/** host:port of a relay address (a ws:// URL stays whole); the short ID when there is none. */
export function relayHost(addr, peerId) {
  if (!addr) return peerId ? peerId.slice(0, 6) + '…' + peerId.slice(-4) : '';
  return addr.replace(/\/[0-9a-f]{64}$/i, '');
}

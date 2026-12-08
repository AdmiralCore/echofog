import { writable } from 'svelte/store';

/** The last network status the shell read from the core: { status, peerCount, state, reason,
 *  sessions }. The shell polls it; other screens (the "you" card of the channels column) only
 *  read it. */
export const netStatus = writable({ status: 'OFFLINE', peerCount: 0, state: 'offline', reason: '', sessions: 0 });

/** The failure classes the core names in `reason`; anything else is treated as no reason. */
const REASONS = ['network', 'policy', 'proxy', 'no-answer', 'timeout', 'bad-entry', 'background', 'other'];

/** Classes that are a whole sentence (what happened and what to do): shown as they are, not
 *  inside "Connecting… {why}". */
const SENTENCES = ['backoff', 'path-limit', 'rejected', 'need-relay', 'no-carrier', 'relay-refused', 'relay-limit'];

/** offline / connecting / connected / no-entry (no entry node and no known card: nothing can be
 *  dialled until the user adds one); a core that only sends the old ONLINE status still works. */
export function netState(net) {
  if (net && (net.state === 'offline' || net.state === 'connecting' || net.state === 'connected' || net.state === 'no-entry')) {
    return net.state;
  }
  return net && net.status === 'ONLINE' ? 'connected' : 'offline';
}

/** The one status line of the shell and the "you" card: a state, the peer count, and for a
 *  connecting node or an offline one the class of the last failure — never an address. */
export function netText(net, t) {
  const state = netState(net);
  const n = Number(net?.peerCount) || 0;
  if (state === 'no-entry') return t('shell.noEntry');
  if (state === 'connected') return n > 0 ? t('shell.peers', { n }) : t('shell.connecting');
  if (SENTENCES.includes(net?.reason)) return t('net.reason.' + net.reason);
  if (state === 'connecting' && REASONS.includes(net?.reason)) {
    return t('shell.connectingWhy', { why: t('net.reason.' + net.reason) });
  }
  if (state === 'offline' && REASONS.includes(net?.reason)) {
    return t('shell.offlineWhy', { why: t('net.reason.' + net.reason) });
  }
  return t('shell.offline');
}

import { writable, derived } from 'svelte/store';
import { App } from '../api.js';

/**
 * True while the running core speaks protocol 2: its exits are free, so the screens leave out prices,
 * deposits and auto-pay. Read from GetProtocol; false until known (and on a core that has no protocol 2).
 */
export const isV2 = writable(false);

/** True once GetProtocol has answered: before that the protocol is unknown, not version 1. */
export const protocolKnown = writable(false);

/**
 * Paid blocks are drawn only when the protocol is known to be 1. An unknown protocol draws nothing,
 * so a protocol 2 node never shows v1 prices, a deposit or auto-pay, not even for a frame.
 */
export const showPaid = derived([isV2, protocolKnown], ([v2, known]) => known && !v2);

/** True while protocol 2 runs without a network: the profile asks for a proxy or Tor it cannot take. */
export const v2Blocked = writable(false);

export async function loadProtocol() {
  let v2 = false;
  try {
    const st = await App.GetProtocol();
    v2 = st?.running === 2;
    v2Blocked.set(!!st?.blocked);
  } catch (_) {
    protocolKnown.set(false); // no answer: unknown, not version 1 (no v1 link, no v1 money)
    return;
  }
  isV2.set(v2);
  protocolKnown.set(true);
}

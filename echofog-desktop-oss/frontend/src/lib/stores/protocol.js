import { writable } from 'svelte/store';
import { App } from '../api.js';

/**
 * True while the running core speaks protocol 2: its exits are free, so the screens leave out prices,
 * deposits and auto-pay. Read from GetProtocol; false until known (and on a core that has no protocol 2).
 */
export const isV2 = writable(false);

export async function loadProtocol() {
  try {
    isV2.set((await App.GetProtocol())?.running === 2);
  } catch (_) {
    isV2.set(false);
  }
}

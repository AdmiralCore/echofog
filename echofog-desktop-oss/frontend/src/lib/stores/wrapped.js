import { writable } from 'svelte/store';
import { App } from '../api.js';

// The recap is counted by the core on this device (docs/protocol/v2/wrapped.md); the store keeps the last one and
// the local "do not show me in recaps" switch. Opening a period counts again.

export const wrappedResult = writable(null);
export const wrappedHidden = writable(false);
export const wrappedLoading = writable(false);
export const wrappedError = writable('');

/** Asks the core for the recap of a group for a period ("2026-03" or "2026"). */
export async function loadWrapped(group, period) {
  wrappedLoading.set(true);
  wrappedError.set('');
  try {
    const r = await App.ChatWrapped(group, period);
    wrappedResult.set(r || null);
  } catch (err) {
    wrappedError.set((err && (err.message || String(err))) || '');
    wrappedResult.set(null);
  } finally {
    wrappedLoading.set(false);
  }
}

/** Reads the switch once. */
export async function loadWrappedHidden() {
  try {
    wrappedHidden.set(!!(await App.WrappedHidden()));
  } catch (_) {
    /* no core yet: the default (off) stays */
  }
}

/** Stores the switch; the next count leaves this account's own events out. */
export async function setWrappedHidden(on) {
  await App.SetWrappedHidden(!!on);
  wrappedHidden.set(!!on);
}

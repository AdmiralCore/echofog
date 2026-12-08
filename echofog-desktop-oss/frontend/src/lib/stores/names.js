import { writable } from 'svelte/store';
import { App } from '../api.js';

/** What the core says about user names (NamesState):
 *  { available, name, findable, renewed, renameFrom, pending: { name, status, retryAt } | null, weekly }.
 *  available is false where the build knows no name server: the window then shows nothing of names. */
export const names = writable({ available: false });

export async function refreshNames() {
  try {
    names.set((await App.NamesState()) || { available: false });
  } catch (_) {
    names.set({ available: false });
  }
}

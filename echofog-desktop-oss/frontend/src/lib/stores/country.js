import { writable, derived } from 'svelte/store';
import { App } from '../api.js';
import { countryNeed } from '../country.js';

/** The last answer of GetCountry: { protocol, code, source, detected, auto } or null before it came. */
export const countryStatus = writable(null);

/** True while the country is neither chosen nor found: the route is the strictest one and direct
 *  connections are off (country.js). */
export const needCountry = derived(countryStatus, countryNeed);

/** Reads the country setting again; the card and the question call it after a change. */
export async function refreshCountry() {
  try {
    countryStatus.set(await App.GetCountry());
  } catch (_) {
    /* no node yet: nothing to say */
  }
}

import { writable } from 'svelte/store';

// the missed calls are kept by the window: the core tells of each once
const KEY = 'echofog.missed';
function load() {
  try { return JSON.parse(localStorage.getItem(KEY) || '{}') || {}; } catch (_) { return {}; }
}

export const missedBook = writable(load());
missedBook.subscribe((book) => {
  try { localStorage.setItem(KEY, JSON.stringify(book)); } catch (_) { /* private mode, tests */ }
});

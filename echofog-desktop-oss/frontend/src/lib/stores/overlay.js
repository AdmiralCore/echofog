import { writable } from 'svelte/store';

// What this viewer wants to see over a stream: scrawls and running comments (call-scrawls.md §6,
// call-danmaku.md §4). A local choice, never sent to anybody; the room's own switches are separate.
const KEY = 'echofog.overlay';

function load() {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || '{}');
    return { scrawls: v.scrawls !== false, comments: v.comments !== false };
  } catch (_) {
    return { scrawls: true, comments: true };
  }
}

export const overlayPrefs = writable(load());
overlayPrefs.subscribe((v) => {
  try { localStorage.setItem(KEY, JSON.stringify(v)); } catch (_) { /* private mode */ }
});

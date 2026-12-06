import { writable } from 'svelte/store';

/** What another app shared and the host holds: { text, files }, or null. The window shows "who to send to" for it. */
export const shareIn = writable(null);

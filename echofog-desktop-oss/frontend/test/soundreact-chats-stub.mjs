import { writable } from 'svelte/store';
// stands in for stores/chats.js for the player of the sounds of reactions
export const messages = writable([]);
export const activeId = writable('');
export const muted = writable(new Set());

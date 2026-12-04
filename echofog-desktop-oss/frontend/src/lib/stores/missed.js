import { writable } from 'svelte/store';

// Who called and when stays in the memory of the window only: the page's storage lies outside the profile and
// outlives it (SEC-REST-1). The book goes with the session, the profile and the contact.
export const missedBook = writable({});

export const wipeMissed = () => missedBook.set({});

export function forgetMissed(peer) {
  missedBook.update((book) => {
    if (!book[peer]) return book;
    const rest = { ...book };
    delete rest[peer];
    return rest;
  });
}

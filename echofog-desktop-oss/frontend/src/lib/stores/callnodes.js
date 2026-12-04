// A call of protocol 2 names its members by device. The roster says whose account each one is
// (people: [{ peer, node }]); names, pictures and "You" are looked up by the account.
import { writable, derived } from 'svelte/store';

const known = writable({});

/** Takes the records of a roster. What was learned stays: a member who left keeps the name. */
export function rememberCallPeople(people) {
    if (!people?.length) return;
    known.update((m) => ({ ...m, ...Object.fromEntries(people.map((p) => [p.peer, p.node])) }));
}

/** accountOf(id): the account behind a call member; any other ID is returned as it is. */
export const accountOf = derived(known, ($m) => (id) => $m[id] || id);

// A call of protocol 2 names its members by device. The roster says whose account each one is
// (people: [{ peer, node, name, avatar }]) and which devices belong to nobody it can tell (unknown);
// names, pictures and "You" are looked up by the account.
import { writable, derived } from 'svelte/store';

const known = writable({});
const cards = writable({}); // account -> { name, avatar } as the core last said
const strangers = writable({});

/** Takes the records of a roster. What was learned stays: a member who left keeps the name. */
export function rememberCallPeople(people, unknown) {
    if (people?.length) {
        known.update((m) => ({ ...m, ...Object.fromEntries(people.map((p) => [p.peer, p.node])) }));
        cards.update((m) => ({ ...m, ...Object.fromEntries(people.map((p) => [p.node, { name: p.name || '', avatar: p.avatar || '' }])) }));
    }
    if (people?.length || unknown?.length) {
        strangers.update((m) => {
            const next = { ...m };
            for (const p of people || []) delete next[p.peer];
            for (const id of unknown || []) next[id] = true;
            return next;
        });
    }
}

/** accountOf(id): the account behind a call member; any other ID is returned as it is. */
export const accountOf = derived(known, ($m) => (id) => $m[id] || id);

/** callCard(account): the name and picture the core gave for an account of a call. */
export const callCard = derived(cards, ($c) => (account) => $c[account]);

/** unknownMember(id): the call has this device and nobody can tell whose it is. */
export const unknownMember = derived(strangers, ($s) => (id) => !!$s[id]);

const REREAD_MS = 10_000;

/** Reads the roster again while a call lasts, so that a name changed in the middle of it shows: no event
 *  of the call tells of that. state is the store of the call; returns the unsubscribe. */
export function followCallPeople(state, read, every = REREAD_MS,
    timers = { set: (f, ms) => setInterval(f, ms), clear: (t) => clearInterval(t) }) {
    let timer = null;
    return state.subscribe((s) => {
        if (s.inCall && timer === null) {
            timer = timers.set(async () => {
                try {
                    const r = await read();
                    rememberCallPeople(r?.people, r?.unknown);
                } catch (_) { /* the node is busy or stopping: the next round reads it */ }
            }, every);
        } else if (!s.inCall && timer !== null) {
            timers.clear(timer);
            timer = null;
        }
    });
}

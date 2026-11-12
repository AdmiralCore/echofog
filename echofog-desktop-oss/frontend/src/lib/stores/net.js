import { writable } from 'svelte/store';

/** The last network status the shell read from the core: { status, peerCount, state, reason,
 *  sessions }. The shell polls it; other screens (the "you" card of the channels column) only
 *  read it. */
export const netStatus = writable({ status: 'OFFLINE', peerCount: 0, state: 'offline', reason: '', sessions: 0 });

export function netState() { return 'offline'; }

export function netText() { return ''; }

import { writable } from 'svelte/store';

// The second room of a voice channel (K6): the node tells of it, or has moved us into the common one.

export const otherRoom = writable(null);
export function otherRoomSeen() {}
export function otherRoomView() { return null; }
export async function followMove() { return false; }
export async function goToOther() {}
export function otherRoomEnded() {}

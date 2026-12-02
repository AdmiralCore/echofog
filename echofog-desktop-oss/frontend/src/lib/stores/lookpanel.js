import { writable } from 'svelte/store';
// The panel "Appearance". Stub: filled in by the implementation commit.
export const LOOK_TABS = [];
export const lookOpen = writable(false);
export const lookTab = writable('themes');
export function openLook(_tab) {}
export function closeLook() {}

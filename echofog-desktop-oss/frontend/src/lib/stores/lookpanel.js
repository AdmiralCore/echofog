import { writable } from 'svelte/store';

/**
 * The panel "Appearance": open or not, and which tab. Tabs are separate components (features/look/*Tab.svelte); a task that
 * adds one adds its id here and its component to LookPanel.svelte. A tab that is not known is the first one.
 */
export const LOOK_TABS = ['themes', 'messages', 'windows'];

export const lookOpen = writable(false);
export const lookTab = writable(LOOK_TABS[0]);

export function openLook(tab) {
  lookTab.set(LOOK_TABS.includes(tab) ? tab : LOOK_TABS[0]);
  lookOpen.set(true);
}
export function closeLook() {
  lookOpen.set(false);
}

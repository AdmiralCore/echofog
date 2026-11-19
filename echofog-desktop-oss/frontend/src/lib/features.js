// UI-HIDE-1 stub (red commit): shows everything, as before. The real module follows.
export const DEST_ALL = [
  { id: 'proxy', label: 'shell.proxy', icon: 'globe', key: 'Ctrl+2' },
  { id: 'wallet', label: 'shell.wallet', icon: 'wallet', key: 'Ctrl+3' },
];
export const railDestinations = (_f) => DEST_ALL;
export const bottomItems = (_f) => [{ id: 'chats', label: 'shell.personal', icon: 'message' }, ...DEST_ALL, { id: 'settings', label: 'shell.settings', icon: 'settings' }];
export const hotkeyView = (key, _f) => ({ '1': 'chats', '2': 'proxy', '3': 'wallet', ',': 'settings' })[key] ?? null;
export const viewAllowed = (_view, _f) => true;
export const hasFunds = (_b) => false;
export const fundsMenuShown = (_f) => false;
import { writable } from 'svelte/store';
/** The flags as the node of this computer says them (UI-HIDE-1). */
export const features = writable({ vpn: false, wallet: false, funds: false });
export async function loadFeatures() {}
export async function setFeatures(_vpn, _wallet) {}

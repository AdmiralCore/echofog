// UI-HIDE-1: which hidden parts of the app are shown. The VPN (the "proxy" section: exits, whole-computer mode, kill
// switch) and the wallet (TON, the vault) are off by default and one place says so: the flags below, read from the node
// of this computer (App.GetFeatures; a build or a tester turns them on with ECHOFOG_FEATURES or in Settings > Advanced).
// Nothing is removed: with a flag on, everything is as it was.
import { writable } from 'svelte/store';

/** `funds`: the wallet or the vault holds money, so the wallet stays reachable from the settings while it is hidden. */
export const features = writable({ vpn: false, wallet: false, funds: false, fundsUnknown: false });

const DEST_ALL = [
  { id: 'proxy', flag: 'vpn', label: 'shell.proxy', icon: 'globe', key: 'Ctrl+2' },
  { id: 'wallet', flag: 'wallet', label: 'shell.wallet', icon: 'wallet', key: 'Ctrl+3' },
];

/** The places of the app at the foot of the rail that the flags allow. */
export const railDestinations = (f) => DEST_ALL.filter((d) => f && f[d.flag]).map(({ flag, ...d }) => d);

/** The tabs of the bottom bar of a very narrow window. */
export const bottomItems = (f) => [
  { id: 'chats', label: 'shell.personal', icon: 'message' },
  ...railDestinations(f),
  { id: 'settings', label: 'shell.settings', icon: 'settings' },
];

/** The view a Ctrl+key opens, or null (a hidden section has no key). */
export function hotkeyView(key, f) {
  if (key === '1') return 'chats';
  if (key === ',') return 'settings';
  const d = DEST_ALL.find((x) => x.key === 'Ctrl+' + key);
  return d && f && f[d.flag] ? d.id : null;
}

/** May this view be drawn. The wallet with funds in it, or one that could not be checked, may even while hidden: the way to the money is never cut. */
export function viewAllowed(view, f) {
  if (view === 'proxy') return !!(f && f.vpn);
  if (view === 'wallet') return !!(f && (f.wallet || f.funds || f.fundsUnknown));
  return true;
}

const positive = (v) => (typeof v === 'number' ? v > 0 : typeof v === 'string' && /^\s*\d*[1-9]\d*(\.\d*)?\s*$|^\s*\d*\.\d*[1-9]\d*\s*$/.test(v));

/** Whether a balance (`ton`, `usdt`) or a vault deposit (`deposit`), as the core writes them, is more than nothing. */
export function hasFunds(b) {
  return !!b && (positive(b.ton) || positive(b.usdt) || positive(b.deposit));
}

/** The item "Wallet (there are funds)" of the settings: only while the wallet is hidden and holds money. */
export const fundsMenuShown = (f) => !!f && !f.wallet && !!f.funds;

/** The wallet is hidden and the balance could not be read, with no earlier answer: say so and still give the way to it. */
export const fundsUnknownShown = (f) => !!f && !f.wallet && !f.funds && !!f.fundsUnknown;

/** Reads the flags from the node of this computer (before login too). An older core keeps the defaults: all hidden. */
export async function loadFeatures(app) {
  try {
    const f = await app.GetFeatures();
    features.update((c) => ({ ...c, vpn: !!f?.vpn, wallet: !!f?.wallet }));
  } catch (_) { /* keep the defaults */ }
}

/** Sets both flags (the tester switch), asking the core to keep them. */
export async function saveFeatures(app, vpn, wallet) {
  await app.SetFeatures({ vpn: !!vpn, wallet: !!wallet });
  features.update((c) => ({ ...c, vpn: !!vpn, wallet: !!wallet }));
}

/**
 * The hidden wallet holds money or not: answered from what was remembered per profile, never from the TON network. A
 * wallet that is off makes no request at all (a request from the user's address would say "this is an EchoFog wallet").
 * The wallet section itself reads the balance when a person opens it.
 */
export async function refreshFunds(_app, profile, { storage = globalThis.localStorage } = {}) {
  let cached = null;
  try { cached = JSON.parse(storage.getItem('echofog.funds.' + (profile || '')) || 'null'); } catch (_) { /* nothing remembered */ }
  features.update((c) => ({ ...c, funds: !!cached?.funds, fundsUnknown: false }));
}

/** The connection report without the VPN line while the VPN is hidden (no empty VPN fields for people who never see it). */
export function reportText(text, f) {
  if (f && f.vpn) return text;
  return String(text || '').split('\n').filter((l) => !/^\s*(vpn(?![a-z])|whole computer:|streams the exit refused:)/i.test(l)).join('\n');
}

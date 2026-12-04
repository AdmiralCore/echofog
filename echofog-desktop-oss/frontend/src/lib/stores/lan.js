import { writable, get } from 'svelte/store';
import { App, on } from '../api.js';
import { offers } from '../platform.js';
import { lanAvailable, lanChecked, isNearby, nearKind, lanBanner } from '../lan.js';

export { lanAvailable, lanChecked, isNearby, nearKind, lanBanner };

/** Nearby contacts (docs/protocol/v2/auto-lan.md section 8), as the core reports them (GetLANDiscovery):
 *  { mode: 'auto'|'on'|'off' (saved), state: 'on'|'off'|'locked'|'unavailable', locked: ''|'anonymous',
 *    nearby: [contact node ids seen on this network now] }. Never an address. */
export const lan = writable({ mode: 'auto', state: 'unavailable', locked: '', nearby: [], outside: 0 });

export async function refreshLan() {
  try {
    const st = await App.GetLANDiscovery();
    lan.set({ mode: st.mode || 'auto', state: st.state || 'unavailable', locked: st.locked || '', nearby: st.nearby || [], outside: Number(st.outside) || 0 });
  } catch (_) {
    /* the node is not started, or a core without the feature */
  }
}

/** The one switch of the settings: on is "auto" (private networks only), off is off. */
export async function setLanOn(on_) {
  await App.SetLANDiscovery(on_ ? 'auto' : 'off');
  await refreshLan();
}

let stop = null;
/** Starts following the core: an event of a contact appearing or leaving, and a slow re-read for the state. */
export function startLan() {
  if (!offers('lan')) return () => {};
  if (stop) return stop;
  refreshLan();
  const off = on('lan:nearby', () => refreshLan());
  const timer = setInterval(refreshLan, 15000);
  stop = () => {
    if (off) off();
    clearInterval(timer);
    stop = null;
  };
  return stop;
}

export { get };

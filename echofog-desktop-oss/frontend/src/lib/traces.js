// SEC-REST-1. The page's storage (localStorage) is kept by the web view outside the profile and outlives it. When a
// profile is deleted, everything there that names chats, groups, people or drafts goes; only how the window looks
// and sounds stays, for the other profiles of this computer.

export const KEEP_KEYS = new Set([
  'echofog.theme', 'echofog.locale', 'echofog.motion', 'echofog.reduceMotion', 'echofog.sounds',
  'echofog.navCollapsed', 'echofog.chatsWidth', 'echofog.chatsCollapsed', 'echofog.logsOrder',
  'echofog.membersPanel', 'echofog.muted', 'echofog.devices', 'echofog.call.layout', 'echofog.overlay',
]);

// the name and the picture that each profile publishes, under its own key
const OWN_PREFIXES = ['echofog.displayName.', 'echofog.avatar.'];

/** Removes every key but the look of the window and, when the deleted profile is named, the name and picture
 *  of the other profiles; returns how many went. A storage that refuses is left as it is. */
export function forgetLocalTraces(storage = globalThis.localStorage, removed = '') {
  const kept = (k) => KEEP_KEYS.has(k) || (!!removed && OWN_PREFIXES.some((p) => k.startsWith(p) && k !== p + removed));
  try {
    const keys = [];
    for (let i = 0; i < storage.length; i++) keys.push(storage.key(i));
    let n = 0;
    for (const k of keys) {
      if (k != null && !kept(k)) {
        storage.removeItem(k);
        n++;
      }
    }
    try { globalThis.sessionStorage?.clear(); } catch (_) { /* nothing to clear */ }
    return n;
  } catch (_) {
    return 0;
  }
}

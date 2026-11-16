// The "copied" tick of a copy button: the icon turns into a tick for a moment and turns back (MOTION-1d). The
// moment is a hold, not an animation: it is the same with motion off, so a person always sees that the copy worked.

import { writable } from 'svelte/store';

/** How long the tick stays, in milliseconds. */
export const COPIED_HOLD = 1200;

/**
 * A store that is true while the tick shows. `done(ok)` is called with what the copy returned: a copy that
 * failed shows no tick; a second copy inside the hold starts the hold again.
 */
export function createCopyFlag({ schedule = (f, ms) => setTimeout(f, ms), cancel = (id) => clearTimeout(id) } = {}) {
  const { subscribe, set } = writable(false);
  let timer = null;
  const stop = () => {
    if (timer !== null) {
      cancel(timer);
      timer = null;
    }
  };
  return {
    subscribe,
    done(ok) {
      stop();
      if (!ok) {
        set(false);
        return;
      }
      set(true);
      timer = schedule(() => {
        timer = null;
        set(false);
      }, COPIED_HOLD);
    },
    reset() {
      stop();
      set(false);
    },
  };
}

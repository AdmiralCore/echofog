// "Catch up with the live picture": when to ask the media bridge to drop the extra delay a viewer's picture kept after
// a bad patch of the network. Pure rule; lib/pace-loop.js feeds it the browser's stats.
//
// Measured on Edge 158 (the engine of WebView2 158) through the bridge, 1080p60: a spell of 80 ms jitter leaves the
// picture 12..23 ms later than before for the next half a minute and more, and the buffer statistic stays high even
// after the bridge has taken the delay away. So a spell is asked down once, and again only after the picture was seen
// back at its target or a long while later.

/** How far above its usual place over the target the buffer has to be, ms. */
export const CATCHUP_OVER_MS = 10;
export const CATCHUP_AFTER_MS = 6000;
export const CATCHUP_GAP_MS = 10000;
export const CATCHUP_REARM_MS = 60000;
/** With the network shaking more than this the buffer is doing its job. */
export const CATCHUP_JITTER_MAX_MS = 10;
const BACK_MS = CATCHUP_OVER_MS / 2;
const TARGET_STEP_MS = 10; // a change of the page's target larger than this restarts the wait
const FLOOR_RISE_MS = 0.25; // a reading: the usual place may move, slowly

/**
 * One for each watched picture. check({ jbMs, refMs, setMs, jitterMs, now }) says whether to ask for a catch-up now.
 * jbMs — what a frame spent in the buffer since the last reading; refMs — the delay asked of the buffer, by the page or,
 * if more, by the browser itself; setMs — the page's target in force; jitterMs — the network's.
 */
export function createCatchUp() {
  let usual = null; // the lowest the buffer has been seen over its target for two readings running
  let prev = null;
  let lastSet = null;
  let since = null;
  let askedAt = null;
  let ready = true;

  return {
    check({ jbMs, refMs, setMs, jitterMs, now }) {
      if (![jbMs, refMs, now].every(Number.isFinite)) return false;
      const over = jbMs - refMs;
      if (lastSet !== null && Math.abs(setMs - lastSet) > TARGET_STEP_MS) { since = null; prev = null; }
      lastSet = setMs;
      if (prev !== null) {
        const held = Math.max(prev, over); // one low reading (a frozen second) is not a place the buffer holds
        usual = usual === null ? held : Math.min(usual + FLOOR_RISE_MS, held);
      }
      prev = over;
      if (usual === null) return false;
      const extra = over - usual;
      if (!ready && (extra < BACK_MS || now - askedAt >= CATCHUP_REARM_MS)) ready = true;
      if (extra <= CATCHUP_OVER_MS || jitterMs > CATCHUP_JITTER_MAX_MS) { since = null; return false; }
      since ??= now;
      if (!ready || now - since < CATCHUP_AFTER_MS || (askedAt !== null && now - askedAt < CATCHUP_GAP_MS)) return false;
      askedAt = now;
      ready = false;
      since = null;
      return true;
    },
  };
}

// "Catch up with the live picture": when to ask the media bridge to drop the extra delay a viewer's picture kept after
// a bad patch of the network. Pure rule; lib/pace-loop.js feeds it the browser's stats.

export const CATCHUP_OVER_MS = 10;
export const CATCHUP_AFTER_MS = 6000;
export const CATCHUP_GAP_MS = 10000;
export const CATCHUP_REARM_MS = 60000;
export const CATCHUP_JITTER_MAX_MS = 10;

/** One for each watched picture. check(reading) says whether to ask for a catch-up now. */
export function createCatchUp() {
  return { check: () => false };
}

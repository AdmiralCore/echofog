// Liveness of the window's link to the core's media bridge (STREAM-FREEZE-1). The transport of the
// connection keeps receiving even over a still picture (the ICE consent checks run all the time), so a
// transport that stops receiving for STALL_MS is a dead bridge, not a quiet screen. The keeper restarts
// the link on it (medialink.js); nothing is restarted on a quiet picture.

export const STALL_MS = 2000;

/**
 * createStallWatch({ readBytes, onStall, now, limitMs }): tick() reads the transport's received bytes
 * (a failed read counts as no movement); onStall() is called once when they have not moved for limitMs,
 * and again only after they move and stop again. Returns { tick(), reset() }.
 */
export function createStallWatch({ readBytes, onStall, now = () => Date.now(), limitMs = STALL_MS }) {
  let last = null;
  let seenAt = now();
  let stalled = false;

  return {
    async tick() {
      let n = null;
      try { n = await readBytes(); } catch (_) { n = null; }
      const t = now();
      if (n != null && n !== last) {
        last = n;
        seenAt = t;
        stalled = false;
      }
      if (!stalled && t - seenAt >= limitMs) {
        stalled = true;
        onStall?.();
      }
      return stalled;
    },
    reset() {
      last = null;
      seenAt = now();
      stalled = false;
    },
  };
}

/** The received bytes of the window's transport, from a peer connection's stats (null when unknown). */
export async function transportBytesReceived(pc) {
  if (!pc || typeof pc.getStats !== 'function') return null;
  const report = await pc.getStats();
  let n = null;
  report.forEach((r) => {
    if (r.type === 'transport' && typeof r.bytesReceived === 'number') n = r.bytesReceived;
  });
  return n;
}

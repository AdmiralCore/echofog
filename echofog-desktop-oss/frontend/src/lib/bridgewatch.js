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

/**
 * What the window shows (FREEZE-1b F1): the frames the videos have shown and how far they have played, summed
 * over the page's videos. null when the page has no video yet. A still picture of a shared screen shows no new
 * frame and so counts as no movement only where the stall rule allows it (see createShowWatch).
 */
export function shownFrames(doc = globalThis.document) {
  const videos = doc?.querySelectorAll?.('video') || [];
  let any = false;
  let n = 0;
  for (const v of videos) {
    if (!v || !v.videoWidth) continue;
    // our own camera preview is not the bridge's picture: it moves whether the bridge is alive or not (FREEZE-3c F1)
    if (typeof v.closest === 'function' && v.closest('[data-own-camera]')) continue;
    any = true;
    n += presentedFrames(v);
  }
  return any ? n : null;
}

// the frames each video has presented, counted by requestVideoFrameCallback (FREEZE-1c item 1): the playing
// time runs on while the bridge is dead, a presented frame does not. A video without the callback counts none.
const presented = new WeakMap();

function presentedFrames(v) {
  let p = presented.get(v);
  if (!p) {
    p = { count: 0 };
    presented.set(v, p);
    if (typeof v.requestVideoFrameCallback === 'function') {
      const step = () => {
        p.count++;
        v.requestVideoFrameCallback(step);
      };
      v.requestVideoFrameCallback(step);
    }
  }
  return p.count;
}

/**
 * createShowWatch({ readShown, readState, onStall, now, limitMs }): the liveness of the bridge by what the
 * window shows and by the bridge's state (FREEZE-1b F1). A state of failed or disconnected is a stall at once;
 * otherwise the shown count must move within limitMs. onStall() is called once per stall; the stall ends only
 * when the shown count moves again. Returns { tick(), reset() }.
 */
export function createShowWatch({ readShown, readState = () => null, readStats, onStall, onProgress, onStuck, paused = () => false, now = () => Date.now(), limitMs = STALL_MS }) {
  let stuckSince = null; // when the decoder was first seen stuck (bytes come, frames do not decode)
  let keyframed = false; // the keyframe request for this stuck spell is made
  let prevLook = null;
  let last = null;
  let seenAt = now();
  let stalled = false;
  let wasPaused = false;
  const stall = () => {
    if (stalled) return;
    stalled = true;
    onStall?.();
  };

  return {
    async tick() {
      let n = null;
      try { n = await readShown(); } catch (_) { n = null; }
      const t = now();
      const st = readState();
      // a hidden window gives no presented frames (FREEZE-1e item 3): the watch waits; shown again, the window starts over
      if (paused()) {
        seenAt = t;
        wasPaused = true;
        return stalled;
      }
      if (wasPaused) {
        seenAt = t;
        wasPaused = false;
      }
      if (n == null) seenAt = t; // no video on the page: nothing shown to judge by (a sound-only call)
      let verdict = 'unknown';
      if (readStats) {
        let stats = null;
        try { stats = await readStats(); } catch (_) { stats = null; }
        const look = { shown: n, decoded: stats?.decoded ?? null, bytes: stats?.bytes ?? null, vbytes: stats?.vbytes ?? null, connected: st === 'connected' };
        verdict = judgeBridge(prevLook || look, look);
        if (n == null && verdict !== 'dead') verdict = 'unknown'; // no video to judge by (FREEZE-1g)
        prevLook = look;
      }
      if (n != null && n !== last) {
        last = n;
        seenAt = t;
        stalled = false;
        onProgress?.();
      }
      if (verdict === 'quiet') seenAt = t; // nothing arrives on a connection that is up: a still screen, not a stall
      // a stuck decoder (FREEZE-1f): a keyframe request after one window, a restart after two; no plain time rule here
      if (verdict === 'stuck') {
        if (stuckSince == null) stuckSince = t;
        const age = t - stuckSince;
        if (!keyframed && age >= limitMs) { keyframed = true; onStuck?.(); }
        if (age >= 2 * limitMs) stall();
      } else {
        if (stuckSince != null) seenAt = t; // the stuck spell is over: the picture's window starts again (FREEZE-1g)
        stuckSince = null;
        keyframed = false;
        if (st === 'failed' || st === 'disconnected') stall();
        else if (t - seenAt >= limitMs) stall();
      }
      return stalled;
    },
    reset() {
      seenAt = now();
      stalled = false;
      stuckSince = null; // a new spell counts from its own start (FREEZE-1g)
      keyframed = false;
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

/** Restarts of the link that came up with no frame after them (FREEZE-1c item 2): each stall with no frame
 *  since the last one counts; `max` in a row escalate once (onEscalate: the bridge is rebuilt), and a frame
 *  (progressed) starts the count again. */
export const NO_FRAME_MAX = 3;

export function createNoFrameEscalation({ max = NO_FRAME_MAX, onEscalate } = {}) {
  let count = 0;
  return {
    stalled() {
      count++;
      if (count < max) return false;
      count = 0;
      onEscalate?.();
      return true;
    },
    progressed() {
      count = 0;
    },
  };
}

/** The rebuild of the media bridge is never two at once, and not again within minGapMs (FREEZE-1d). */
export function createRebuildGate({ minGapMs = 10000, now = () => Date.now() } = {}) {
  let busy = false;
  let doneAt = null;
  return {
    tryStart() {
      if (busy) return false;
      if (doneAt != null && now() - doneAt < minGapMs) return false;
      busy = true;
      return true;
    },
    done() {
      busy = false;
      doneAt = now();
    },
    /** the pause still to wait (ms); 0 when none, or while a rebuild is under way */
    pauseLeft() {
      if (busy || doneAt == null) return 0;
      return Math.max(0, minGapMs - (now() - doneAt));
    },
  };
}

/**
 * createDeferredRetry({ gate, run, setTimer, clearTimer }): a rebuild request that the gate refuses for the pause
 * is not lost (FREEZE-1e case C): one timer for the rest of the pause runs it again; a request while a rebuild is
 * under way is silent (busy) and is run after it if one was deferred (wanted). A run that fails still frees the
 * gate (case D). cancel() drops a deferred request when the call ends. request() returns started|deferred|busy.
 */
export function createDeferredRetry({ gate, run, setTimer = setTimeout, clearTimer = clearTimeout }) {
  let timer = null;
  let wanted = false;
  let lastArg;
  const start = (arg) => {
    Promise.resolve()
      .then(() => run(arg))
      .catch(() => {})
      .finally(() => {
        gate.done();
        if (wanted) {
          wanted = false;
          retry.request(lastArg);
        }
      });
    return 'started';
  };
  const retry = {
    request(arg) {
      lastArg = arg;
      if (gate.tryStart()) return start(arg);
      const left = gate.pauseLeft();
      if (left <= 0) {
        return 'busy';
      }
      wanted = true;
      if (timer == null) {
        timer = setTimer(() => {
          timer = null;
          wanted = false;
          retry.request(lastArg);
        }, left);
      }
      return 'deferred';
    },
    cancel() {
      if (timer != null) clearTimer(timer);
      timer = null;
      wanted = false;
    },
  };
  return retry;
}

/**
 * judgeBridge(prev, cur): what the window's last look says (FREEZE-1e item 4). Each look has shown (the presented
 * frames), decoded (the inbound video's frames decoded), bytes (the transport's bytes received) and connected.
 *   alive   - the shown frames moved
 *   frozen  - frames arrive and decode, none shown: the freeze
 *   dead    - the transport does not move and the connection is not up
 *   quiet   - nothing arrives over a connection that is up: a still screen, not a freeze (no restart)
 *   unknown - not enough to say (the caller keeps the plain rule)
 */
export function judgeBridge(prev, cur) {
  if (cur.shown != null && prev.shown != null && cur.shown !== prev.shown) return 'alive';
  const decodedKnown = cur.decoded != null && prev.decoded != null;
  if (decodedKnown && cur.decoded > prev.decoded) return 'frozen';
  const bytesFlat = cur.bytes != null && prev.bytes != null && cur.bytes === prev.bytes;
  if (bytesFlat && !cur.connected) return 'dead';
  const bytesMoved = cur.vbytes != null && prev.vbytes != null && cur.vbytes > prev.vbytes; // the video's bytes (FREEZE-1g)
  if (decodedKnown && cur.decoded === prev.decoded && bytesMoved && cur.connected) return 'stuck';
  if (decodedKnown && cur.decoded === prev.decoded && cur.connected) return 'quiet';
  return 'unknown';
}

/** The inbound video frames decoded and the transport's bytes received, from the peer connection's stats (null when unknown). */
export async function readInbound(pc) {
  if (!pc || typeof pc.getStats !== 'function') return null;
  const report = await pc.getStats();
  let decoded = null;
  let bytes = null; // the transport's: all of it, audio too (dead only)
  let vbytes = null; // the video's own bytes received (the stuck verdict, FREEZE-1g)
  report.forEach((r) => {
    if (r.type === 'inbound-rtp' && r.kind === 'video') {
      if (typeof r.framesDecoded === 'number') decoded = (decoded ?? 0) + r.framesDecoded;
      if (typeof r.bytesReceived === 'number') vbytes = (vbytes ?? 0) + r.bytesReceived;
    }
    if (r.type === 'transport' && typeof r.bytesReceived === 'number') bytes = r.bytesReceived;
  });
  return { decoded, bytes, vbytes };
}

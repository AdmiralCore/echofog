// Functions over a stream (drawing, comments, viewers, photo, clips, effects, reactions) run on their own
// layer above the video (STREAM-FREEZE-1). The contract they keep:
//   - the video element, its MediaStream and its track are not touched (no captureStream, no replaceTrack);
//   - a function that throws is switched off, the picture is not;
//   - a function that takes more than FUNCTION_BUDGET_MS a frame is slowed down (every other frame), and
//     after SLOW_LIMIT such frames it is switched off with the reason "budget";
//   - each function has a switch the person can use;
//   - a frame of the stream is read only through the snapshot service, at most once a second per stream.

export const FUNCTION_BUDGET_MS = 50;
export const SLOW_LIMIT = 3;
export const SNAPSHOT_GAP_MS = 1000;

/**
 * createOverlay({ name, draw, budgetMs, slowLimit, now, onOff }): frame(...args) runs draw once and never
 * throws; it returns whether it drew. state is 'on' or 'off', reason says why it is off ('error',
 * 'budget', 'switched'). enable() turns it on again (the person's switch).
 */
export function createOverlay({ name, draw, budgetMs = FUNCTION_BUDGET_MS, slowLimit = SLOW_LIMIT, now = () => performance.now(), onOff }) {
  let state = 'on';
  let reason = '';
  let slow = 0;
  let throttled = false;
  let skip = false;

  const off = (why) => {
    if (state === 'off') return;
    state = 'off';
    reason = why;
    onOff?.(name, why);
  };

  return {
    name,
    get state() { return state; },
    get reason() { return reason; },
    frame(...args) {
      if (state !== 'on') return false;
      if (throttled) {
        skip = !skip;
        if (skip) return false;
      }
      const t0 = now();
      try {
        draw(...args);
      } catch (_) {
        off('error');
        return false;
      }
      if (now() - t0 > budgetMs) {
        slow++;
        throttled = true;
        if (slow >= slowLimit) off('budget');
      }
      return true;
    },
    enable() {
      if (state === 'on') return;
      state = 'on';
      reason = '';
      slow = 0;
      throttled = false;
    },
    disable() {
      state = 'off';
      reason = 'switched';
    },
  };
}

/**
 * createSnapshots({ read, minGapMs, now }): get(streamId) returns the frame the last read took when it is
 * newer than minGapMs, else reads it once (concurrent asks share one read). Functions take frames here,
 * never from the video element directly.
 */
export function createSnapshots({ read, minGapMs = SNAPSHOT_GAP_MS, now = () => Date.now() }) {
  const cache = new Map();
  const inflight = new Map();
  return {
    async get(streamId) {
      const c = cache.get(streamId);
      const t = now();
      if (c && t - c.at < minGapMs) return c.value;
      if (inflight.has(streamId)) return inflight.get(streamId);
      const p = (async () => {
        try {
          const value = await read(streamId);
          cache.set(streamId, { at: now(), value });
          return value;
        } finally {
          inflight.delete(streamId);
        }
      })();
      inflight.set(streamId, p);
      return p;
    },
    drop(streamId) {
      cache.delete(streamId);
    },
  };
}

/**
 * createToggles(initial): the switches of the functions the person can see and change. set(name, on),
 * isOn(name), list() -> [{ name, on }].
 */
export function createToggles(initial = {}) {
  const on = new Map(Object.entries(initial));
  return {
    isOn: (name) => on.get(name) !== false,
    set(name, value) {
      on.set(name, !!value);
    },
    list: () => [...on.entries()].map(([name, v]) => ({ name, on: v !== false })),
  };
}

/** Watches long tasks of the page (over 50 ms) when the browser reports them; returns a stop function. */
export function watchLongTasks(onTask, PO = globalThis.PerformanceObserver) {
  if (!PO) return () => {};
  try {
    const obs = new PO((list) => {
      for (const e of list.getEntries()) onTask(e.duration, e.startTime);
    });
    obs.observe({ type: 'longtask', buffered: false });
    return () => obs.disconnect();
  } catch (_) {
    return () => {};
  }
}

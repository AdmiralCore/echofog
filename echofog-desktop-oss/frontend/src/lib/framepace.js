// Evenness of what the window shows (PIC-PACE-1): the intervals between the frames a <video> presents, from
// requestVideoFrameCallback. One watcher per video element (observeVideo): the bridge watch (bridgewatch.js)
// and the pace meter are two readers of the same callback chain, never two chains.
//
// The meter keeps cumulative histograms (1 ms steps up to 100 ms, then a tail), so any number of readers
// diff two snapshots of their own and no reader takes anything from another. A callback allocates nothing.

const BUCKETS = 100; // 0..99 ms, one more cell for the tail
const TAIL_RING = 16; // the last tail values, for the maximum
const MAX_SHARE = 8; // callbacks the browser skipped are shared among at most this many frames
const GAP_RESET_MS = 1000; // a gap this long is a hidden page or a pause: no interval is taken from it

/** createPaceMeter(): { onFrame(now, meta), snapshot() } — meta is the frame metadata of requestVideoFrameCallback. */
export function createPaceMeter() {
  const hist = new Int32Array(BUCKETS + 1);
  const err = new Int32Array(BUCKETS + 1);
  const ring = new Float64Array(TAIL_RING);
  let tailSeq = 0;
  let n = 0;
  let lastT = null, lastPresented = 0, lastRtp = null;
  let presented = 0, decSum = 0, decN = 0;

  const bucket = (ms) => (ms >= BUCKETS ? BUCKETS : ms < 0 ? 0 : Math.floor(ms));

  return {
    onFrame(now, meta) {
      const m = meta || {};
      const t = typeof m.presentationTime === 'number' ? m.presentationTime
        : typeof m.expectedDisplayTime === 'number' ? m.expectedDisplayTime : now;
      const pf = typeof m.presentedFrames === 'number' ? m.presentedFrames : null;
      const rtp = typeof m.rtpTimestamp === 'number' ? m.rtpTimestamp : null;
      if (pf != null) presented = pf;
      if (typeof m.processingDuration === 'number') { decSum += m.processingDuration; decN++; }
      if (lastT != null && t - lastT <= GAP_RESET_MS && t >= lastT) {
        let frames = pf != null && lastPresented != null ? pf - lastPresented : 1;
        frames = frames < 1 ? 1 : frames > MAX_SHARE ? MAX_SHARE : frames;
        const share = (t - lastT) / frames;
        let capShare = null;
        if (rtp != null && lastRtp != null) {
          const cap = ((rtp - lastRtp) >>> 0) / 90; // 90 kHz ticks to ms
          if (cap < GAP_RESET_MS) capShare = cap / frames;
        }
        for (let i = 0; i < frames; i++) {
          hist[bucket(share)]++;
          if (share >= BUCKETS) { ring[tailSeq % TAIL_RING] = share; tailSeq++; }
          if (capShare != null) err[bucket(Math.abs(share - capShare))]++;
          n++;
        }
      }
      lastT = t;
      if (pf != null) lastPresented = pf;
      if (rtp != null) lastRtp = rtp;
    },
    snapshot() {
      return { n, hist: hist.slice(), err: err.slice(), ring: ring.slice(), tailSeq, presented, decSum, decN };
    },
  };
}

// value at fraction p of the counts d (a diff of two histograms); the tail answers with its largest value
function percentile(d, total, p, tailMax) {
  const need = Math.max(1, Math.ceil(total * p));
  let c = 0;
  for (let i = 0; i < BUCKETS; i++) {
    c += d[i];
    if (c >= need) return i + 0.5;
  }
  return tailMax;
}

const round1 = (v) => Math.round(v * 10) / 10;

/**
 * paceStats(a, b, { fps, hz }): the evenness between two snapshots of one meter, or null when the window
 * saw no interval. The period is 1000 / min(the stream's frame rate, the screen's refresh rate); with
 * neither known the counts of long intervals are null.
 * frames — frames presented; p50 p95 p99 maxMs — intervals between shows (ms); longPct — share of intervals longer
 * than 1.5 periods (%); stutters — intervals longer than 2 periods; paceErrP95 — p95 of |show interval − capture
 * interval| (the capture interval from the RTP timestamps), ms; decMs — mean processingDuration, ms.
 */
export function paceStats(a, b, { fps = null, hz = null } = {}) {
  if (!a || !b) return null;
  const total = b.n - a.n;
  if (total <= 0) return null;
  const d = new Array(BUCKETS + 1);
  let tailCount = 0;
  for (let i = 0; i <= BUCKETS; i++) d[i] = b.hist[i] - a.hist[i];
  tailCount = d[BUCKETS];
  // the largest of the tail values added since a (the ring holds the last TAIL_RING of them)
  let tailMax = 0;
  const added = Math.min(b.tailSeq - a.tailSeq, TAIL_RING);
  for (let i = 0; i < added; i++) tailMax = Math.max(tailMax, b.ring[(b.tailSeq - 1 - i) % TAIL_RING]);
  let maxMs = 0;
  if (tailCount > 0) maxMs = tailMax || BUCKETS;
  else for (let i = BUCKETS - 1; i >= 0; i--) if (d[i] > 0) { maxMs = i + 0.5; break; }

  const rate = Math.min(fps || Infinity, hz || Infinity);
  let longPct = null, stutters = null;
  if (Number.isFinite(rate) && rate > 0) {
    const period = 1000 / rate;
    let long = 0, stut = 0;
    for (let i = 0; i <= BUCKETS; i++) {
      if (!d[i]) continue;
      const v = i === BUCKETS ? Infinity : i + 0.5;
      if (v > 1.5 * period) long += d[i];
      if (v > 2 * period) stut += d[i];
    }
    longPct = round1((100 * long) / total);
    stutters = stut;
  }
  const e = new Array(BUCKETS + 1);
  let errTotal = 0;
  for (let i = 0; i <= BUCKETS; i++) { e[i] = b.err[i] - a.err[i]; errTotal += e[i]; }
  const decN = b.decN - a.decN;
  return {
    frames: Math.max(0, b.presented - a.presented),
    p50: percentile(d, total, 0.5, tailMax),
    p95: percentile(d, total, 0.95, tailMax),
    p99: percentile(d, total, 0.99, tailMax),
    maxMs,
    longPct,
    stutters,
    paceErrP95: errTotal > 0 ? percentile(e, errTotal, 0.95, BUCKETS) : null,
    decMs: decN > 0 ? round1(((b.decSum - a.decSum) * 1000) / decN) : null,
  };
}

// one watcher per video: the callback chain, the count the bridge watch reads and the pace meter
const watchers = new WeakMap();

/**
 * observeVideo(v): the watcher of a <video> — { count, meter, supported } — made and started on the first call;
 * the same object after that. Without requestVideoFrameCallback it counts nothing (supported false).
 */
export function observeVideo(v) {
  if (!v || typeof v !== 'object') return null;
  let w = watchers.get(v);
  if (w) return w;
  w = { count: 0, meter: createPaceMeter(), supported: typeof v.requestVideoFrameCallback === 'function' };
  watchers.set(v, w);
  if (w.supported) {
    const step = (now, meta) => {
      w.count++;
      w.meter.onFrame(now, meta);
      v.requestVideoFrameCallback(step);
    };
    v.requestVideoFrameCallback(step);
  }
  return w;
}

/** medianHz(intervalsMs): the refresh rate from the median of the intervals between animation frames (null: none). */
export function medianHz(intervals) {
  if (!intervals || !intervals.length) return null;
  const s = [...intervals].sort((x, y) => x - y);
  const mid = s.length >> 1;
  const med = s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
  return med > 0 ? 1000 / med : null;
}

let hz = null;
let probing = false;

/** The screen's refresh rate, measured once (null until it is). */
export const screenHz = () => hz;

/** probeScreenHz(): starts the measurement (about 40 animation frames) if it is not done or under way. */
export function probeScreenHz(raf = globalThis.requestAnimationFrame?.bind(globalThis)) {
  if (hz != null || probing || typeof raf !== 'function') return;
  probing = true;
  const times = [];
  const step = (t) => {
    times.push(t);
    if (times.length < 40) { raf(step); return; }
    const gaps = [];
    for (let i = 1; i < times.length; i++) gaps.push(times[i] - times[i - 1]);
    hz = medianHz(gaps);
    probing = false;
  };
  raf(step);
}

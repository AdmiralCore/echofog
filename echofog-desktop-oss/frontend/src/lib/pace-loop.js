// The loop that keeps the picture buffer of watched streams right: reads the browser's stats, applies lib/pace.js.
// No imports of the app (api, stores), so the same code runs in the call service, in tests and on the measuring stand.
import { videoTarget, smoothed } from './pace.js';

export const PACE_EVERY_MS = 2000;

/** What a track slot is for the loop: 'video' for a watched picture, 'audio' for the sound of a stream, else null.
 *  Our own preview ('p*'), the voices of the room ('a*') and whispers ('w*') are not part of it. */
export function paceKind(slot, kind) {
  if (!slot) return null;
  if (kind === 'video' && !slot.startsWith('p')) return 'video';
  if (kind === 'audio' && slot.startsWith('s')) return 'audio';
  return null;
}

function setPlayout(receiver, ms, log) {
  try {
    if ('jitterBufferTarget' in receiver) receiver.jitterBufferTarget = ms;
    else if ('playoutDelayHint' in receiver) receiver.playoutDelayHint = ms / 1000;
  } catch (e) {
    log?.warn?.('call', 'could not set the playout buffer', { err: String(e?.message || e) });
  }
}

/**
 * ctx: () => AudioContext | null (for its output latency); setTimer/clearTimer: setInterval/clearInterval by default.
 * add(receiver, 'video'|'audio'), start(), stop(), tick() (one check; start() runs it every PACE_EVERY_MS).
 */
export function createPace({ ctx = () => null, setTimer = setInterval, clearTimer = clearInterval, log = null, every = PACE_EVERY_MS } = {}) {
  const video = new Set();
  const audio = new Set();
  let timer = null;
  let jitter = null;
  let audioJb = null;
  let last = 0;

  const drop = (set) => { for (const r of [...set]) if (r.track?.readyState === 'ended') set.delete(r); };

  async function tick() {
    drop(video); drop(audio);
    if (!video.size) return;
    let jit = 0;
    for (const rx of video) {
      const rep = await rx.getStats();
      rep.forEach((r) => { if (r.type === 'inbound-rtp' && r.kind === 'video' && Number.isFinite(r.jitter)) jit = Math.max(jit, r.jitter * 1000); });
    }
    jitter = smoothed(jitter, jit);
    let ajb = 0;
    for (const rx of audio) {
      const rep = await rx.getStats();
      rep.forEach((r) => {
        if (r.type === 'inbound-rtp' && r.kind === 'audio' && r.jitterBufferEmittedCount > 0) ajb = Math.max(ajb, (r.jitterBufferDelay / r.jitterBufferEmittedCount) * 1000);
      });
    }
    audioJb = smoothed(audioJb, ajb);
    const c = ctx();
    const outLatMs = c ? ((c.outputLatency || 0) + (c.baseLatency || 0)) * 1000 : 0;
    last = videoTarget({ jitterMs: jitter ?? 0, hasAudio: audio.size > 0, audioJbMs: audioJb ?? 0, outLatMs });
    for (const rx of video) setPlayout(rx, last, log);
  }

  return {
    add(receiver, kind) { (kind === 'audio' ? audio : video).add(receiver); },
    start() {
      if (timer !== null) return;
      timer = setTimer(() => tick().catch((e) => log?.warn?.('call', 'playout check failed', { err: String(e?.message || e) })), every);
      tick().catch(() => {});
    },
    stop() {
      if (timer !== null) clearTimer(timer);
      timer = null; video.clear(); audio.clear(); jitter = null; audioJb = null;
    },
    tick,
    /** The last target set, ms. */
    get target() { return last; },
  };
}

// How long a viewer holds a picture before showing it. Pure rules; the call service feeds them the browser's stats.
//
// Measured on Edge 157 (the engine of WebView2 157), 1080p60 H.264, picture and sound on separate streams as the
// bridge sends them: with no target the sound reaches the page ~127 ms after the picture (audio buffer 30 ms,
// output latency 42 ms, the rest is the capture and packetizing chain), and each ms of the video receiver's
// jitterBufferTarget moves that offset by about -1 ms. Capture to screen is ~40 ms with no target and grows by the
// same amount as the target. So a picture that waits for its sound costs latency; one without sound need not.

/** What the sound chain adds that the stats do not show (capture and packetizing), ms. Measured on the stand. */
export const AUDIO_SKEW_MS = 60;
/** The picture's real extra delay is its target minus this (target 120 gave a 102 ms buffer), ms. */
export const VIDEO_TARGET_OFFSET_MS = 19;
/** The sound may trail the picture by this much: well inside the 45 ms the viewer gets for it, and the trailing side
 *  is the one eyes forgive, ms. */
export const SYNC_AIM_MS = 30;
export const TARGET_MAX_MS = 200;
const JITTER_MAX_MS = 150;

const fin = (x) => (Number.isFinite(x) ? x : 0);
const clamp = (x, lo, hi) => Math.max(lo, Math.min(hi, x));

/** The buffer the network asks for: 2.5 times the measured jitter, nothing on a clean path. */
export function jitterTarget(jitterMs) {
  return clamp(Math.round(2.5 * fin(jitterMs)), 0, JITTER_MAX_MS);
}

/** The picture delay that lines it up with the sound (target for the video receiver). */
export function syncTarget({ audioJbMs, outLatMs }) {
  return clamp(Math.round(fin(audioJbMs) + fin(outLatMs) + AUDIO_SKEW_MS + VIDEO_TARGET_OFFSET_MS - SYNC_AIM_MS), 0, TARGET_MAX_MS);
}

/** The jitterBufferTarget for a video receiver. A stream with no sound follows the network alone. */
export function videoTarget({ jitterMs, hasAudio, audioJbMs, outLatMs }) {
  const net = jitterTarget(jitterMs);
  if (!hasAudio) return net;
  return clamp(Math.max(net, syncTarget({ audioJbMs, outLatMs })), 0, TARGET_MAX_MS);
}

/**
 * The temporal layer (frame rate) a viewer subscribes to: the highest that divides the screen rate evenly, so every
 * frame is shown for the same number of refreshes; with none dividing, the highest the screen can show. An unknown
 * screen (0) keeps the highest layer. 0 when no layer is offered.
 */
export function layerFps(screenHz, sourceFps, layers) {
  const l = (layers || []).filter((f) => f > 0 && (!sourceFps || f <= sourceFps)).sort((a, b) => b - a);
  if (!l.length) return 0;
  if (!(screenHz > 0)) return l[0];
  const even = l.find((f) => screenHz % f === 0);
  if (even) return even;
  return l.find((f) => f <= screenHz) ?? l[l.length - 1];
}

/** A running average that ignores a reading that is not a number. */
export function smoothed(prev, x, a = 0.2) {
  if (!Number.isFinite(x)) return prev;
  if (prev === null || prev === undefined || !Number.isFinite(prev)) return x;
  return prev + (x - prev) * a;
}

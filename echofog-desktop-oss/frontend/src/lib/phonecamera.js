// The camera of a call of two on the phone (PHONE-VIDEO-CALL-1). Pure parts: which stream is the other person's
// picture, which preset the phone sends, what the camera is asked for, and what a refusal means.

/** The picture of the other person: the lowest video line of the call (v0, v1, …), not a screen, a preview or mine. */
export function remoteVideo(streams) {
  const lines = Object.keys(streams || {})
    .filter((k) => /^v\d+$/.test(k))
    .sort((a, b) => Number(a.slice(1)) - Number(b.slice(1)));
  return lines.length ? streams[lines[0]] : null;
}

/** The preset the camera is sent at: a phone sends 360p, and 720p only by the user's choice; a computer keeps its own. */
export function cameraQualityId({ phone, hd, fallback }) {
  if (!phone) return fallback;
  return hd ? '720p30' : '360p30';
}

/** What getUserMedia is asked for. A phone names the side the camera faces; a computer, the device. */
export function cameraConstraints({ phone, facing, quality, deviceId }) {
  const video = { width: { ideal: quality.width }, height: { ideal: quality.height }, frameRate: { ideal: quality.fps, max: quality.fps } };
  if (phone) video.facingMode = { ideal: facing === 'environment' ? 'environment' : 'user' };
  else if (deviceId) video.deviceId = { exact: deviceId };
  return { video, audio: false };
}

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

/**
 * getUserMedia for the camera. Right after the app comes back from the background the phone still holds the camera
 * for a moment and the first try fails with NotReadableError: one more try after `again` ms.
 */
export async function openCamera(getUserMedia, constraints, again = 300) {
  try {
    return await getUserMedia(constraints);
  } catch (err) {
    if (err?.name !== 'NotReadableError') throw err;
    await wait(again);
    return getUserMedia(constraints);
  }
}

/**
 * Puts the camera track into the sender of the camera line. replaceTrack of a line that was negotiated recvonly or
 * inactive "succeeds" and sends nothing (the direction cannot be mended without a new offer), so what the line
 * really is goes back: { direction, current, sends }.
 */
export async function putCameraTrack(tx, track) {
  await tx.sender.replaceTrack(track);
  const current = tx.currentDirection || '';
  return { direction: tx.direction, current, sends: current === 'sendonly' || current === 'sendrecv' };
}

/** What the sender of the camera really sends: { packets, bytes, codec, encoder, limit } from getStats of the connection. */
export async function videoSent(pc, sender) {
  const out = { packets: 0, bytes: 0, codec: '', encoder: '', limit: '' };
  const report = await pc.getStats(sender.track || null);
  const codecs = {};
  report.forEach((r) => { if (r.type === 'codec') codecs[r.id] = r.mimeType; });
  report.forEach((r) => {
    if (r.type !== 'outbound-rtp' || r.kind !== 'video') return;
    out.packets += r.packetsSent || 0;
    out.bytes += r.bytesSent || 0;
    out.codec = codecs[r.codecId] || out.codec;
    out.encoder = r.encoderImplementation || out.encoder;
    out.limit = r.qualityLimitationReason || out.limit;
  });
  return out;
}

/** Whether my own picture has anything to show: a camera that gives no frames is muted. */
export const previewShows = (track) => track?.readyState === 'live' && !track.muted;

/**
 * Looks several times whether the camera is sent: a camera or an encoder may start slowly, so one look says too
 * much. `read` gives videoSent, `alive` says the same camera is still on. Returns { problem, sent }: problem is ''
 * as soon as packets leave; after the last look 'nosend' when my picture shows and nothing leaves, 'failed' when
 * there is no picture either; null when the camera changed meanwhile.
 */
export async function watchSending({ read, track, alive, every = 2000, times = 5 }) {
  let sent = null;
  for (let i = 0; i < times; i++) {
    await wait(every);
    if (!alive()) return { problem: null, sent };
    sent = await read();
    if (!alive()) return { problem: null, sent };
    if (sent.packets > 0) return { problem: '', sent };
  }
  return { problem: previewShows(track) ? 'nosend' : 'failed', sent };
}

/** The other side: front becomes rear and back. */
export const nextFacing = (facing) => (facing === 'environment' ? 'user' : 'environment');

/** What the failure of getUserMedia means for the person: denied (to settings), busy, none, or anything else. */
export function cameraProblem(errorName) {
  switch (errorName) {
    case 'NotAllowedError':
    case 'SecurityError':
      return 'denied';
    case 'NotReadableError':
    case 'AbortError':
      return 'busy';
    case 'NotFoundError':
    case 'OverconstrainedError':
      return 'none';
    default:
      return 'failed';
  }
}

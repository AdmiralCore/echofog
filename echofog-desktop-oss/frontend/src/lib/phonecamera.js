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

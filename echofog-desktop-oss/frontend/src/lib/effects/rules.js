// The rules of the effects of themes: when they are drawn and when they stand (LOOK-8). Pure functions, no DOM.
export const FX_KEY = 'echofog.fx';

/**
 * 'on' (all moves), 'still' (layers stand, no particles) or 'off' (no layers): from the switch and the motion level
 * ('full', 'moderate' or 'off'; the system's "reduce motion" arrives as 'off').
 */
export function fxMode(switchOn, level) {
  if (!switchOn || level === 'off') return 'off';
  return level === 'moderate' ? 'still' : 'on';
}

/** true while a call carries a picture: our camera or screen, or a watched stream. A voice call does not. */
export function callBusy(s) {
  if (!s || !s.inCall) return false;
  return !!(s.isCameraOn || s.isScreenSharing || (Array.isArray(s.watching) && s.watching.length > 0));
}

/** true when nothing may be drawn now: the window is hidden, a call carries a picture, or there is nothing to move. */
export function fxHalted({ hidden, call, mode }) {
  return !!hidden || !!call || mode !== 'on';
}

/** the switch from a stored value: only 'off' turns it off, anything else is on (the default) */
export function validFx(v) {
  return v !== 'off';
}

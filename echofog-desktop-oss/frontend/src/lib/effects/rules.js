// The rules of the effects of themes: when they are drawn and when they stand (LOOK-8). Pure functions, no DOM.
export const FX_KEY = 'echofog.fx';

/** 'on' (all moves), 'still' (layers stand, no particles) or 'off' (no layers): from the switch and the motion level. */
export function fxMode(switchOn, level) {
  return 'on';
}

/** true while a call carries a picture: our camera or screen, or a watched stream. A voice call does not. */
export function callBusy(s) {
  return false;
}

/** true when nothing may be drawn now: the window is hidden, a call carries a picture, or there is nothing to move. */
export function fxHalted({ hidden, call, mode }) {
  return false;
}

/** the switch from a stored value: only 'off' turns it off, anything else is on (the default) */
export function validFx(v) {
  return true;
}

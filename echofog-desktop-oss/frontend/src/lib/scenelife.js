// The life of the 3D background canvas of a window (components/ThemeLayers.svelte): what happens when the browser does not give the
// WebGL context back, and when the window goes to a screen with another scale.

/** Calls onStuck once if nothing disarms it within `wait` ms of arm(); arming twice keeps one timer. */
export function createStuckTimer(onStuck, { wait = 1500, set = (f, ms) => setTimeout(f, ms), clear = (id) => clearTimeout(id) } = {}) {
  let id = null;
  const disarm = () => { if (id !== null) { clear(id); id = null; } };
  return {
    arm() { if (id === null) id = set(() => { id = null; onStuck(); }, wait); },
    disarm,
  };
}

/**
 * Tells every change of devicePixelRatio (a window moved to a screen with another scale does not change its CSS size, so no
 * ResizeObserver tells it). A media query matches one ratio, so it is asked anew after every change. Returns the stop.
 */
export function watchDpr(win, changed) {
  if (!win || typeof win.matchMedia !== 'function') return () => {};
  let mq = null;
  let on = null;
  const drop = () => { if (mq) mq.removeEventListener?.('change', on); mq = null; };
  const watch = () => {
    drop();
    mq = win.matchMedia(`(resolution: ${win.devicePixelRatio || 1}dppx)`);
    on = () => { watch(); changed(); };
    mq.addEventListener?.('change', on);
  };
  watch();
  return drop;
}

// The life of the 3D background canvas of a window (components/ThemeLayers.svelte): what happens when the browser does not give the
// WebGL context back, and when the window goes to a screen with another scale.

export function createStuckTimer() {
  return { arm() {}, disarm() {} };
}

export function watchDpr() {
  return () => {};
}

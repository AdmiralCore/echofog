// The life of one 3D background canvas (components/ThemeLayers.svelte).

export function createScene() {
  return { frame() {}, resize() {}, alive: () => false, release() {} };
}

export function watchDpr() {
  return () => {};
}

// Sizes and colours for the 3D backgrounds (components/ThemeLayers.svelte draws them by the shared loop).
export const BIG_AREA = 300000; // px² of a window: above this the scene is drawn smaller
export const BIG_SCALE = 0.6; // measured in LOOK-0: half the CPU at 30 frames a second

export const MAX_DPR = 1.5; // a denser screen does not make the scene dearer than this

/** The size of the canvas for a window of w by h CSS px on a screen of scale dpr: 0.6 of it for a big window, at least 2 px. */
export function canvasSize(w, h, dpr = 1) {
  const d = Number.isFinite(dpr) && dpr > 1 ? Math.min(dpr, MAX_DPR) : 1;
  const k = (w * h > BIG_AREA ? BIG_SCALE : 1) * d;
  return { w: Math.max(2, Math.round(w * k)), h: Math.max(2, Math.round(h * k)) };
}

/** [r, g, b] 0..255 from the computed colour of an element: rgb(), rgba() or color(srgb …); grey when it is not understood. */
export function parseRgb(s) {
  const str = String(s || '');
  const m = (str.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
  if (m.length < 3 || !/^(rgba?|color)\(/.test(str)) return [128, 128, 128];
  const k = /^color\(/.test(str) ? 255 : 1;
  return m.map((v) => Math.max(0, Math.min(255, Math.round(v * k))));
}

// Where a context menu goes (UI-POLISH-2): one helper for every context menu of the window. The
// menu opens to the right and below its point, and up or to the left when that would leave the
// window; it never leaves the window, and a menu taller than the window scrolls.

/**
 * The place of a menu of `size` ({w, h}) opened at `point` ({x, y}) inside `view` ({w, h}).
 * Returns { left, top, width, maxHeight } for position: fixed.
 */
export function placeAt(point, size, view, margin = 8) {
  const width = Math.min(size.w, view.w - 2 * margin);
  const height = Math.min(size.h, view.h - 2 * margin);
  let left = point.x;
  if (left + width > view.w - margin) left = point.x - width; // not to the right: to the left
  left = Math.max(margin, Math.min(left, view.w - width - margin));
  let top = point.y;
  if (top + height > view.h - margin) top = point.y - height; // not below: above the point
  top = Math.max(margin, Math.min(top, view.h - height - margin));
  return { left, top, width, maxHeight: view.h - 2 * margin };
}

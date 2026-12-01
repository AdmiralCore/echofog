// Where a context menu goes (UI-POLISH-2): stub for the red tests.

/** The place of a menu of the given size opened at a point, inside the view. */
export function placeAt(point, size, view, margin = 8) {
  return { left: 0, top: 0, width: size.w, maxHeight: view.h };
}

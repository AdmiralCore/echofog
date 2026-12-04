// Measuring a field that grows with its text.

/** Calls again() when the width of node changes. Returns the stop. */
export function watchWidth(node, again, Observer = globalThis.ResizeObserver) {
  if (!Observer) return () => {};
  let width = -1;
  const observer = new Observer(() => {
    if (node.clientWidth === width) return; // the height again() sets is reported here too
    width = node.clientWidth;
    again();
  });
  observer.observe(node);
  return () => observer.disconnect();
}

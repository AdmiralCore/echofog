// Which toned texts are on the screen: one observer for all of them, so that a long feed animates only what is seen.

let observer = null;
const watched = new Map(); // node -> callback

function answer(entries) {
  const latest = new Map(); // a batch may hold several answers for one node: the newest one stands
  for (const e of entries) latest.set(e.target, e.isIntersecting);
  for (const [node, seen] of latest) watched.get(node)?.(seen);
}

/** Calls cb(true|false) as `node` comes to the screen and leaves it. Returns what stops watching. */
export function watchToneVisible(node, cb) {
  if (typeof IntersectionObserver === 'undefined') {
    cb(true);
    return () => {};
  }
  if (!observer) observer = new IntersectionObserver(answer, { rootMargin: '80px' });
  watched.set(node, cb);
  observer.observe(node);
  return () => {
    if (!watched.delete(node)) return;
    observer.unobserve(node);
    if (!watched.size) {
      observer.disconnect();
      observer = null;
    }
  };
}

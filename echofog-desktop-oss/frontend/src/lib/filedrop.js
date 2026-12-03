// Dropping things on the window. Stubs: the behaviour follows in the next commit.

/** Stops the web view from opening anything dropped outside a zone that takes it. */
export function installDropGuard(win = window) {}

/** Where a drop on this element goes: { kind: 'here' }, { kind: 'chat', id } or null. */
export function dropRoute(el) {
  return null;
}

/** Sends files dropped at (x, y) to the chat under the pointer. */
export async function handleFileDrop(x, y, paths, deps) {}

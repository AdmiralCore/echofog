// Keeps the link between the window and the core's media bridge alive during a call.

export function createLinkKeeper() {
  return {
    lost() {},
    up() {},
  };
}

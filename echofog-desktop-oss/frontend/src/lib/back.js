// What is open over the chat list of a narrow window, the newest last: the system's Back of the phone
// closes the top one (MainActivity asks window.__efback). A part of the window says when it is open and
// how it closes; nothing here knows which parts there are.

const open = [];

/** One thing Back can close. set(on) as it opens and goes, destroy() with its component. */
export function backLayer(close) {
  const me = { close };
  const set = (on) => {
    const at = open.indexOf(me);
    if (on && at < 0) open.push(me); // a repeat keeps its place
    else if (!on && at >= 0) open.splice(at, 1);
  };
  return { set, destroy: () => set(false) };
}

/** Closes the newest open layer; false when there is none, and the app may leave. */
export function goBack() {
  const top = open[open.length - 1];
  if (!top) return false;
  top.close();
  return true;
}

export function installBack(win) {
  win.__efback = goBack;
}

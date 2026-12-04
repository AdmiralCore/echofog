// What is open over the chat list of a narrow window, the newest last: the system's Back of the phone
// closes the top one (MainActivity asks window.__efback).

/** One thing Back can close. */
export function backLayer(close) {
  return { set() {}, destroy() {} };
}

/** Closes the newest open layer; false when there is none. */
export function goBack() {
  return false;
}

export function installBack(win) {}

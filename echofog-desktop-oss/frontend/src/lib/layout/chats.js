// The layout of the list and the chat (LOOK-FIX-2b), pure. The area of the chats is `width` wide; `stored` is the width of the list the
// user chose (localStorage, never rewritten here). The chat keeps at least MIN_CHAT; a list that does not fit is shown narrower, down
// to the smaller of what the user chose and the default; when even that does not fit the view is narrow (the list or the chat, like a
// phone). Before the area is measured the width comes from the window, so a small window is narrow from the first paint.
export const MIN_CHAT = 380;
export const LIST_MIN = 250;
export const LIST_MAX = 460;
export const LIST_DEFAULT = 320;
const RAIL = 56; // the rail of spaces; under 640 px there is a bottom bar instead and nothing is taken from the width
const NO_RAIL_UNDER = 640;

/** The chosen width of the list as a number within the limits; anything else is the default. */
export function clampList(stored) {
  const n = Number(stored);
  if (!Number.isFinite(n) || n <= 0) return LIST_DEFAULT;
  return Math.round(Math.max(LIST_MIN, Math.min(LIST_MAX, n)));
}

/** { narrow, list }: `list` is the width to show (px), meaningful when not narrow. An unknown width is not narrow. */
export function chatsLayout(width, stored) {
  const chosen = clampList(stored);
  if (!Number.isFinite(width) || width <= 0) return { narrow: false, list: chosen };
  const floor = Math.min(chosen, LIST_DEFAULT);
  const room = Math.floor(width) - MIN_CHAT;
  if (room < floor) return { narrow: true, list: floor };
  return { narrow: false, list: Math.min(chosen, room) };
}

/** The width of the area of the chats before it is measured, from the width of the window. */
export function initialChatsWidth(innerWidth) {
  if (!Number.isFinite(innerWidth) || innerWidth <= 0) return 1000;
  return innerWidth < NO_RAIL_UNDER ? innerWidth : innerWidth - RAIL;
}

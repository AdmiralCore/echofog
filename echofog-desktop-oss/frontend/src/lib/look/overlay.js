// While the open group has a look of its own (PRESET-2-UI) the stores of the look carry it, but it is not the user's choice: nothing of
// it may be saved. The stores ask isOverlay() before they write to the storage, and the layers of the windows read a group's picture or
// video from the memory map below instead of the user's own file, which is never touched.
let on = false;
export const isOverlay = () => on;
export function setOverlay(v) { on = !!v; }

let media = {};
/** { zone: Blob } of the group look now in force, or {} */
export function setMediaOverlay(m) { media = m && typeof m === 'object' ? { ...m } : {}; }
export const mediaOverlay = (zone) => (Object.prototype.hasOwnProperty.call(media, zone) ? media[zone] : undefined);

// Dropping things on the window. A drop the page does not handle makes the web view open what was dropped (a file, a
// link, the picture of a bubble: it then offers a download), so everything outside a zone is refused. Zones: the open
// chat (data-drop-here), a chat row or a space (data-drop-chat). Files from the file manager reach the page through
// Wails (OnFileDrop); Go asks the user in its own dialog, naming the chat, before anything is sent.

const EDITABLE = 'input, textarea, [contenteditable=""], [contenteditable="true"]';
const ZONE = '[data-drop-here], [data-drop-chat]';

const carriesFiles = (e) => Array.from(e.dataTransfer?.types || []).includes('Files');

/** Stops the web view from opening anything dropped outside a zone that takes it. */
export function installDropGuard(win = window) {
  const guard = (e) => {
    // a zone of the page's own (reordering of channels and spaces) has taken the drag already
    if (e.defaultPrevented) return;
    const files = carriesFiles(e);
    // text dragged into a field is inserted there by the browser itself
    if (!files && e.target?.closest?.(EDITABLE)) return;
    e.preventDefault();
    if (e.type !== 'drop' && e.dataTransfer) e.dataTransfer.dropEffect = files && e.target?.closest?.(ZONE) ? 'copy' : 'none';
  };
  // pictures and links are draggable by nature; there is nowhere to put them (protocol 2 has no forwarding)
  win.addEventListener('dragstart', (e) => {
    if (e.target?.closest?.('img, a[href]') && !e.target.closest('[draggable="true"]')) e.preventDefault();
  });
  win.addEventListener('dragover', guard);
  win.addEventListener('drop', guard);
}

/** Where a drop on this element goes: { kind: 'here' }, { kind: 'chat', id } or null. */
export function dropRoute(el) {
  const zone = el?.closest?.(ZONE);
  if (!zone) return null;
  if (zone.hasAttribute('data-drop-chat')) return { kind: 'chat', id: zone.getAttribute('data-drop-chat') };
  return { kind: 'here' };
}

/**
 * Sends files dropped at (x, y) to the chat under the pointer: the open one as with the paper clip; a row or a space
 * opens that chat first. deps: elementAt, activeId, chats, channel, openChat, showChats, send.
 */
export async function handleFileDrop(x, y, paths, deps) {
  if (!paths?.length) return;
  const route = dropRoute(deps.elementAt(x, y));
  if (!route) return;
  const id = route.kind === 'chat' ? route.id : deps.activeId();
  const conv = deps.chats().find((c) => c.id === id);
  if (!conv?.can?.files) return;
  if (route.kind === 'chat') {
    deps.showChats();
    if (deps.activeId() !== id) await deps.openChat(id);
    if (deps.activeId() !== id) return; // another chat was opened meanwhile
  }
  await deps.send(conv, paths, deps.channel());
}

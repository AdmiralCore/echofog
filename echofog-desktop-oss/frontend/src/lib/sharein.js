// "Share → EchoFog" from another app (PHONE-SHARE-IN-1). The host keeps what was shared (a text and the addresses of
// files) and tells the window the text and the count only; the window asks who gets it.

/** True when the host's report carries something to send: { text, files }. */
export function hasShare(share) {
  return !!share && typeof share === 'object' && (!!share.text || Number(share.files) > 0);
}

/** The chats a share may go to, by a part of the name (any case): not a closed one, not one where the user cannot write. */
export function chatsFor(chats, query) {
  const q = String(query || '').trim().toLowerCase();
  return (chats || []).filter((c) => !c.closed && c.can?.send !== false && (!q || String(c.name || '').toLowerCase().includes(q)));
}

/** The field of a chat with the shared text after what is written there: nothing written is lost. */
export function mergeDraft(old, text) {
  const a = String(old || '');
  const b = String(text || '');
  if (!b) return a;
  return a ? a + '\n' + b : b;
}

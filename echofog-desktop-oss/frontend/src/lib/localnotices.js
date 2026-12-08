// The service lines of a direct chat that only this device shows (internal/v2/app/localnotice.go): the core gives a
// code and a time, the words are here. They are not messages: nothing of them is sent or kept in the log.
const CODES = ['session-reset', 'code-verified', 'new-device', 'device-off', 'name-moved'];

/** The messages with the lines among them by time; with older messages not loaded, older lines wait for them. */
export function withNotices(messages, notices, tr, name, hasOlder) {
  if (!notices || !notices.length) return messages;
  const out = messages.slice();
  notices.forEach((n, k) => {
    if (!CODES.includes(n.code) || (hasOlder && (!messages.length || n.at < messages[0].ts))) return;
    let i = out.length;
    while (i > 0 && out[i - 1].ts > n.at) i--;
    out.splice(i, 0, { id: `local:${n.at}:${k}`, system: true, mine: false, sender: '', text: tr('chats.local.' + n.code, { name }), ts: n.at });
  });
  return out;
}

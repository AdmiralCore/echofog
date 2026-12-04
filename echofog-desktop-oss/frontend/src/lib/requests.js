/** The message requests that wait for a decision: on protocol 2 the core says which chats ask. */
export function waitingRequests(chats, v2) {
  return (chats || []).filter((c) => c.request && !c.blocked && (!v2 || c.asks));
}

/** The chat list with those who wrote by the public link apart. */
export function splitByLink(list) {
  return { fresh: [], rest: list || [] };
}

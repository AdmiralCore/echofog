/** The message requests that wait for a decision: on protocol 2 the core says which chats ask. */
export function waitingRequests(chats, v2) {
  return (chats || []).filter((c) => c.request && !c.blocked && (!v2 || c.asks));
}

/** The chat list with those who wrote by the public link apart. */
export function splitByLink(list) {
  const fresh = [], rest = [];
  for (const c of list || []) (c.byLink && c.request && !c.blocked ? fresh : rest).push(c);
  return { fresh, rest };
}

/** The sections of the chat list, the empty ones left out; `title` gives the words of a key. */
export function listSections({ spaces, people, withSpaces }, title) {
  const { fresh, rest } = splitByLink(people);
  return [
    ...(withSpaces ? [{ key: 'spaces', title: title('chats.sectionSpaces'), list: spaces }] : []),
    { key: 'bylink', title: title('chats.sectionByLink'), list: fresh },
    { key: 'people', title: title('chats.sectionPeople'), list: rest },
  ].filter((s) => s.list.length);
}

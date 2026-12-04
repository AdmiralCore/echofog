// Who may be named in a chat, and whom the field of each chat has picked.
import { writable } from 'svelte/store';
import { App } from '../api.js';
import { short } from '../format.js';
import { peopleOf } from '../mentions.js';

export const mentionPeople = writable({}); // conversation id -> [{ id, show, label }]

const picks = new Map(); // conversation id -> Map(label -> node ID); it outlives the field, as drafts do
export function pickedFor(convId) {
  if (!picks.has(convId)) picks.set(convId, new Map());
  return picks.get(convId);
}

const loading = new Set();
export async function loadPeople(conv, nameOf) {
  const put = (list) => mentionPeople.update((all) => ({ ...all, [conv.id]: list }));
  if (conv.kind !== 'group') {
    put([{ id: conv.peerId, show: conv.name, label: short(conv.peerId) }]);
    return;
  }
  if (loading.has(conv.id)) return;
  loading.add(conv.id);
  try {
    put(peopleOf(await App.ListGroupMembers(conv.groupId), nameOf, short));
  } catch (_) {
    // the list stays as it was: the text is written without it
  } finally {
    loading.delete(conv.id);
  }
}

/** The names this side knows for those a message names. */
export function atNames(msg, nameOf, people) {
  const ids = msg.mentions || [];
  return [...ids.map(nameOf), ...(people || []).filter((p) => ids.includes(p.id)).map((p) => p.label), ...ids.map((i) => short(i))];
}

export const withNames = (parts) => parts;

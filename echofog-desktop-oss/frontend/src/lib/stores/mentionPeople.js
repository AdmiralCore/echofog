// Who may be named in a chat, and whom the field of each chat has picked.
import { writable } from 'svelte/store';
import { App } from '../api.js';
import { short } from '../format.js';
import { peopleOf } from '../mentions.js';
import { me } from './session.js';

export const mentionPeople = writable({}); // conversation id -> [{ id, show, label }]

const picks = new Map(); // conversation id -> Map(label -> node ID); it outlives the field, as drafts do
export function pickedFor(convId) {
  if (!picks.has(convId)) picks.set(convId, new Map());
  return picks.get(convId);
}

// another profile (or none) starts with nothing picked and no lists
let profile = '';
me.subscribe((v) => {
  if (v.id === profile) return;
  profile = v.id;
  picks.clear();
  mentionPeople.set({});
});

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

/**
 * The parts of a message as this screen reads them: "@<short ID>" of one named becomes the name known here, and
 * mine becomes you. Only the view changes: a name only I gave is never written into a message.
 */
export function withNames(parts, msg, nameOf, mine, you) {
  const names = new Map();
  for (const id of msg.mentions || []) {
    const name = id === mine ? you : nameOf(id);
    // a contact without a name is called by a cut of the ID: that is no better than what is written
    if (name && name !== short(id, 4) && name !== id.slice(0, 8)) names.set('@' + short(id), '@' + name);
  }
  return names.size ? parts.map((p) => (p.mention && names.has(p.text) ? { ...p, text: names.get(p.text) } : p)) : parts;
}

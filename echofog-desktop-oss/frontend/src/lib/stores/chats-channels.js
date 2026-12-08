// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get } from 'svelte/store';
import { App, errText } from '../api.js';
import { tr } from '../i18n/index.js';
import { activeChannel, messages, hasOlder, thread, openConv, activeId, channels, mainChannel, voiceRoster, chatError } from './chats-state.js';
import { reload } from './chats-open.js';

/** Shows another channel of the open group ('' the main one). */
export async function openChannel(id) {
  if (get(activeChannel) === id) return;
  activeChannel.set(id);
  messages.set([]);
  hasOlder.set(false);
  thread.set(null);
  await reload();
}

/** Reads the open group's channels and voice rooms again (unread counts, calls going on). */
export async function loadChannels() {
  const conv = openConv();
  if (!conv || conv.kind !== 'group') return;
  try {
    const list = (await App.ChatChannels(conv.ref)) || [];
    if (get(activeId) !== conv.id) return;
    channels.set(list);
    if (get(activeChannel) && !list.some((c) => c.id === get(activeChannel) && !c.voice && !c.category)) openChannel(''); // removed
  } catch (_) { /* an older core: no channels */ }
  try {
    const main = (await App.ChatMainChannel(conv.ref)) || {};
    if (get(activeId) === conv.id) mainChannel.set(main);
  } catch (_) { /* an older core: no settings of the main channel */ }
  await loadVoiceRoster();
}

/** Reads who is in each voice room of the open group (the core's call book, never the log). */
export async function loadVoiceRoster() {
  const conv = openConv();
  if (!conv || conv.kind !== 'group') return;
  const next = {};
  await Promise.all(get(channels).filter((c) => c.voice && !c.category).map(async (ch) => {
    try {
      next[ch.id] = ((await App.ChatVoiceRoster(conv.ref, ch.id)) || []).map((m) => m.peerId);
    } catch (_) { /* an older core, or the room is gone: the list's own members stand */ }
  }));
  if (get(activeId) === conv.id) voiceRoster.set(next);
}

/** Changes the open group's main channel: { name, topic, readOnly, slowSecs, open }. */
export async function saveMainChannel(spec) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatMainChannelSave(conv.ref, { id: '', name: (spec.name || '').trim(), voice: false, topic: (spec.topic || '').trim(), readOnly: !!spec.readOnly,
      position: 0, parent: '', category: false, slowSecs: spec.slowSecs || 0, open: spec.open || '', overrides: spec.overrides || [] });
    await loadChannels();
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return false;
  }
}

/** Puts a channel, a room or the main channel ('') of the open group in a category ('' none). */
export async function placeChannel(id, parent) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatChannelPlace(conv.ref, id, parent || '');
    await loadChannels();
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return false;
  }
}

/** Turns the open group's default headings (text, voice) into categories: [textId, voiceId], or null. */
export async function setupCategories() {
  const conv = openConv();
  if (!conv) return null;
  try {
    const ids = await App.ChatCategoriesSetup(conv.ref, tr('chats.text'), tr('chats.voice'));
    await loadChannels();
    return ids;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return null;
  }
}

/** Creates a category of the open group: a heading its channels and rooms sit under. */
export async function createCategory(name) {
  const conv = openConv();
  if (!conv || !name.trim()) return null;
  try {
    const ch = await App.ChatChannelSave(conv.ref, { id: '', name: name.trim(), voice: false, topic: '', readOnly: false, position: 0, parent: '', category: true, slowSecs: 0, open: '' });
    await loadChannels();
    return ch;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return null;
  }
}

/** Creates a channel (or a voice room) in the open group, in a category (parent) or none; broadcast: a read-only feed of posts. */
export async function createChannel(name, voice, parent = '', broadcast = false) {
  const conv = openConv();
  if (!conv || !name.trim()) return null;
  try {
    const ch = await App.ChatChannelSave(conv.ref, { id: '', name: name.trim(), voice: !!voice, topic: '', readOnly: !!broadcast, broadcast: !!broadcast && !voice, position: 0, parent, category: false, slowSecs: 0, open: '' });
    await loadChannels();
    return ch;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return null;
  }
}

/** Changes a channel or a category of the open group: { id, name, topic, readOnly, position, parent, slowSecs, overrides }. */
export async function saveChannel(ch) {
  const conv = openConv();
  if (!conv) return false;
  try {
    await App.ChatChannelSave(conv.ref, { id: ch.id, name: ch.name.trim(), voice: !!ch.voice, topic: (ch.topic || '').trim(), readOnly: !!ch.readOnly || !!ch.broadcast, broadcast: !!ch.broadcast,
      position: ch.position || 0, parent: ch.parent || '', category: !!ch.category, slowSecs: ch.slowSecs || 0, open: '', overrides: ch.overrides || [] });
    await loadChannels();
    return true;
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
    return false;
  }
}

/** Puts a channel at index among the channels of its kind. */
export async function moveChannel(id, index) {
  const conv = openConv();
  if (!conv) return;
  try {
    await App.ChatChannelMove(conv.ref, id, index);
    await loadChannels();
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
  }
}

/** Removes a channel of the open group. */
export async function removeChannel(id) {
  const conv = openConv();
  if (!conv) return;
  try {
    await App.ChatChannelRemove(conv.ref, id);
    if (get(activeChannel) === id) await openChannel('');
    await loadChannels();
  } catch (err) {
    chatError.set(errText(err, tr('chats.err.channel')));
  }
}

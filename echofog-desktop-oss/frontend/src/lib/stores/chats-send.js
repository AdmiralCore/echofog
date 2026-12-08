// A part of the chats store (chats.js), which is what the rest of the app imports.
import { get } from 'svelte/store';
import { App, errText } from '../api.js';
import { playEvent } from '../sounds.js';
import { tr } from '../i18n/index.js';
import { reactionGate } from './feed.js';
import { parseVoice } from '../voice.js';
import { resendHow } from '../delivery.js';
import { onPhone } from '../platform.js';
import { openConv, chatError, chatNote, openRef, activeId, thread, messages, inCall, chats, refOf } from './chats-state.js';
import { norm, upsert, beforeInThread, before } from './chats-message.js';
import { acceptRequest } from './chats-list.js';

/** Sends a message to the open chat: plain, an answer (replyTo) or a comment (threadRoot). The
 *  optional metadata is a JSON block the core validates and carries unchanged (a drawing). */
export async function send(text, { replyTo = '', threadRoot = '', metadata = '', mentions = [], mentionAll = false } = {}) {
  text = text.trim();
  const conv = openConv();
  if (!text || !conv) return false;
  chatError.set('');
  chatNote.set('');
  try {
    // answering a request accepts it: the stranger becomes a contact
    if (conv.kind === 'direct' && conv.request) await acceptRequest(conv, '');
    const m = norm(await App.ChatSend(openRef(conv), { text, replyTo, thread: threadRoot, metadata, mentions, mentionAll }));
    // shown at once; the core's change event follows with the same message
    if (get(activeId) === conv.id && m.id) {
      if (m.thread) thread.update((th) => (th && th.root === m.thread ? { ...th, messages: upsert(th.messages, m, beforeInThread, false) } : th));
      else messages.update((list) => upsert(list, m, before, false));
    }
    playEvent('chat.send', { quiet: inCall() });
    return true;
  } catch (err) {
    chatError.set(opError(err, 'chats.err.notSent'));
    return false;
  }
}

/** Sends a message that was given up once more, as a new one; the old one keeps its mark. */
export async function sendAgain(m) {
  const conv = openConv();
  const how = conv && resendHow(m, onPhone());
  if (how === 'text') {
    return send(m.text, { replyTo: m.replyTo, threadRoot: m.thread, metadata: m.meta, mentions: m.mentions, mentionAll: m.mentionsAll });
  }
  // the copy of the file on this device goes out anew (it carries the "forwarded from" mark)
  if (how === 'file') return op((ref) => App.ChatForward(ref, m.id, ref), 'chats.err.notSent');
  const voice = how === 'voice' && parseVoice(m);
  if (!voice) return false;
  const clip = await voiceClip(conv, m);
  if (!clip?.audio) {
    chatError.set(clip?.error || tr('chats.voice.noplay'));
    return false;
  }
  return sendVoice({ chat: conv.id, audio: clip.audio, levels: btoa(String.fromCharCode(...voice.wave)), replyTo: m.replyTo, thread: m.thread });
}

/** The chat open now: a recording is sent where it began. */
export const openChatId = () => get(activeId);

/** Sends a recording ({ audio, levels } in base64) to the chat it began in. */
export async function sendVoice({ chat, audio, levels, replyTo = '', thread: root = '' }) {
  const open = openConv();
  const conv = !chat || (open && open.id === chat) ? open : get(chats).find((c) => c.id === chat);
  if (!conv) return false;
  chatError.set('');
  try {
    if (conv.kind === 'direct' && conv.request) await acceptRequest(conv, '');
    const here = open && conv.id === open.id;
    const m = norm(await App.ChatSendVoice(here ? openRef(conv) : conv.ref, { audio, levels, replyTo, thread: root }));
    if (get(activeId) === conv.id && m.id) {
      if (m.thread) thread.update((th) => (th && th.root === m.thread ? { ...th, messages: upsert(th.messages, m, beforeInThread, false) } : th));
      else messages.update((list) => upsert(list, m, before, false));
    }
    playEvent('chat.send', { quiet: inCall() });
    return true;
  } catch (err) {
    chatError.set(opError(err, 'chats.err.notSent'));
    return false;
  }
}

/** The clip of a voice message: { audio } in base64, { fetching } while it comes, { failed }, or { error } in words. */
export async function voiceClip(conv, m) {
  try {
    return await App.ChatVoiceClip(m.channel ? { ...conv.ref, channel: m.channel } : conv.ref, m.id);
  } catch (err) {
    return { error: errText(err, tr('chats.voice.noplay')) };
  }
}

// the core's refusals in the user's words
export function opError(err, fallback) {
  const s = errText(err, tr(fallback));
  if (/not every member/.test(s)) return tr('chats.err.needsUpgrade');
  if (/not allowed/.test(s)) return tr('chats.err.notAllowed');
  if (/bad event body/.test(s)) return tr('chats.err.badBody');
  const slow = /slow mode: you can write again in (\d+) s/.exec(s);
  if (slow) return tr('chats.slowWait', { t: slow[1] });
  return s;
}

export async function op(fn, fallback) {
  const conv = openConv();
  if (!conv) return false;
  chatError.set('');
  try {
    await fn(conv.ref);
    return true;
  } catch (err) {
    chatError.set(opError(err, fallback));
    return false;
  }
}

export const editMessage = (id, text) => op((ref) => App.ChatEdit(ref, id, text.trim()), 'chats.err.notEdited');
export const deleteMessage = (id) => op((ref) => App.ChatDelete(ref, id), 'chats.err.notDeleted');
// one person's reactions are held to the combo frequency limit (docs/protocol/v2/combos.md §5):
// spam must not make the whole chat flicker, so the event is refused here and nothing is written
export const react = (id, emoji, on) => {
  if (!reactionGate(Date.now())) {
    chatError.set(tr('chats.err.reactTooFast'));
    return Promise.resolve(false);
  }
  return op((ref) => App.ChatReact(ref, id, emoji, on), 'chats.err.notReacted');
};
/** Sends a poll ({ question, options, multi }, already within the limits) to the open chat; '' when done, else why not. */
export async function sendPoll(poll, { replyTo = '', threadRoot = '' } = {}) {
  const conv = openConv();
  if (!conv || !poll) return tr('chats.err.notSent');
  chatError.set('');
  try {
    const m = norm(await App.ChatPollSend(openRef(conv), { ...poll, replyTo, thread: threadRoot }));
    if (get(activeId) === conv.id && m.id) {
      if (m.thread) thread.update((th) => (th && th.root === m.thread ? { ...th, messages: upsert(th.messages, m, beforeInThread, false) } : th));
      else messages.update((list) => upsert(list, m, before, false));
    }
    playEvent('chat.send', { quiet: inCall() });
    return '';
  } catch (err) {
    const why = opError(err, 'chats.err.notSent');
    chatError.set(why);
    return why;
  }
}
/** Sets my vote on a poll: the option numbers, none to withdraw. */
export const votePoll = (id, choices) => op((ref) => App.ChatPollVote(ref, id, choices), 'chats.poll.notVoted');
/** Closes a poll of mine. */
export const closePoll = (id) => op((ref) => App.ChatPollClose(ref, id), 'chats.poll.notClosed');
export const pinMessage = (id, on) => op((ref) => App.ChatPin(ref, id, on), 'chats.err.notPinned');

/** Forwards a message of the open chat to the chat `to`; '' when done, else why not, in the user's words. */
export async function forwardMessage(id, to) {
  const conv = openConv();
  if (!conv || !to) return tr('chats.err.notForwarded');
  chatError.set('');
  chatNote.set('');
  try {
    await App.ChatForward(openRef(conv), id, refOf(to));
    chatNote.set(tr('chats.forwardDone', { name: to.name }));
    return '';
  } catch (err) {
    return opError(err, 'chats.err.notForwarded');
  }
}

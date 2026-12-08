import { get } from 'svelte/store';
import { playEvent } from '../sounds.js';
import { tr, lang } from '../i18n/index.js';
import { onGroupPost, clearTransfers } from './files.js';
import { saved } from './saved.js';
import { wipeMissed } from './missed.js';
import { focused, chatNote, chatError, inCall, closeOpen, chats, activeId } from './chats-state.js';
import { reloadOpen } from './chats-open.js';
import { loadChats } from './chats-list.js';
import { tellWindow, listening } from './chats-events.js';
export { chats, activeId, listedChats, activeGroupCalls, channels, activeChannel, mainChannel, voiceRoster, messages, hasOlder, pins, thread, quotes, chatError, chatNote, membersVersion, refOf } from './chats-state.js';
export { norm, shown, preview, avatarSrc } from './chats-message.js';
export { muted, toggleMuted } from './chats-notify.js';
export { openChannel, loadChannels, loadVoiceRoster, saveMainChannel, placeChannel, setupCategories, createCategory, createChannel, saveChannel, moveChannel, removeChannel } from './chats-channels.js';
export { openChat, threads, threadsShown, loadThreads, setThreadTitle, loadOlder, loadPins, fetchQuote, openThread, closeThread, markRead } from './chats-open.js';
export { loadChats, addContact, deleteContact, acceptRequest, dismissRequest, dismissAllRequests, blockPeer, blockRequest, unblockPeer, createGroup, joinGroup, leaveGroup } from './chats-list.js';
export { send, sendAgain, openChatId, sendVoice, voiceClip, editMessage, deleteMessage, react, sendPoll, votePoll, closePoll, pinMessage, forwardMessage } from './chats-send.js';

if (typeof window !== 'undefined') {
  document.addEventListener('visibilitychange', tellWindow);
  window.addEventListener('focus', tellWindow);
  window.addEventListener('focus', () => focused.set(true));
  window.addEventListener('blur', () => focused.set(false));
}

// a file posted in a group shows like a message we sent (the log brings the message itself)
onGroupPost(async (_conv, m) => {
  if (m.queued > 0) chatNote.set(tr('chats.note.queued', { n: m.queued }));
  if (m.failed > 0) chatError.set(tr('chats.err.failed', { n: m.failed }));
  playEvent('chat.send', { quiet: inCall() });
});

export function closeChats() {
  closeOpen();
  wipeMissed();
  chats.set([]);
  clearTransfers(); // another profile may log in next
  saved.set([]);
}

// a switch of the language says again what was worded when it was read: the rows, the lines of calls, the open chat
let spoken = '';
lang.subscribe((now) => {
  const was = spoken;
  spoken = now;
  if (!was || was === now || !listening) return;
  loadChats();
  if (get(activeId)) reloadOpen();
});

// The window's notification choices for a chat (WIRE-CHAT-NOTIFY-1): what the chat's channel tells the user about,
// and how long it is silenced. The calls are the node's (app_notify.go); the times are unix seconds.
import { App } from './api.js';
import { NOTIFY_MODES, muteUntilFor } from './notifychoices.js';

export { NOTIFY_MODES, MUTE_CHOICES, muteUntilFor } from './notifychoices.js';

/** Sets what the chat tells the user about. */
export async function setChatNotify(ref, mode) {
  if (!NOTIFY_MODES.includes(mode)) throw new Error('unknown notification mode');
  return App.SetChatNotify(ref, mode);
}

/** Silences the chat for a choice of MUTE_CHOICES, or turns the sound back on ('on'). */
export async function muteChat(ref, choice) {
  return App.SetChatMutedUntil(ref, muteUntilFor(choice, Math.floor(Date.now() / 1000)));
}

/** Follows (on) or stops following a thread of the chat by its root message. */
export async function followThread(ref, root, on) {
  return App.ChatFollow(ref, root, !!on);
}

/** The roots of the threads a chat follows (the node's list). */
export async function followedRoots(ref) {
  return App.ChatFollowing(ref);
}

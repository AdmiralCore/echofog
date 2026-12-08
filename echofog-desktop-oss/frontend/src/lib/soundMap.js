// The map of events to sounds: one table, read by the player, the tests and the report (reports/SOUND-MAP-1.md).
// `where` is the file of src/lib that plays the event; the test checks that its text names the event.

export const SOUND_MAP = [
  { event: 'ui.button', sound: 'click', where: 'soundMap.js' },
  { event: 'ui.switch.on', sound: 'toggleOn', where: 'soundMap.js' },
  { event: 'ui.switch.off', sound: 'toggleOff', where: 'soundMap.js' },
  { event: 'ui.tab', sound: 'tab', where: 'soundMap.js' },
  { event: 'ui.dialog.open', sound: 'open', where: 'soundMap.js' },
  { event: 'ui.dialog.close', sound: 'close', where: 'soundMap.js' },
  { event: 'chat.send', sound: 'send', where: 'stores/chats.js' },
  { event: 'chat.receive.open', sound: 'receiveOpen', where: 'stores/chats-notify.js' },
  { event: 'chat.receive', sound: 'receive', where: 'stores/chats-notify.js' },
  { event: 'chat.mention', sound: 'mention', where: 'stores/chats-notify.js' },
  { event: 'chat.reaction', sound: 'reaction', where: 'stores/soundreact.js' },
  { event: 'file.received', sound: 'fileIn', where: 'stores/files.js' },
  { event: 'file.sent', sound: 'fileOut', where: 'stores/files.js' },
  { event: 'voice.rec.start', sound: 'recStart', where: 'features/chat/VoiceButton.svelte' },
  { event: 'voice.rec.stop', sound: 'recStop', where: 'features/chat/VoiceButton.svelte' },
  { event: 'voice.rec.cancel', sound: 'recCancel', where: 'features/chat/VoiceButton.svelte' },
  { event: 'call.incoming', sound: 'ring', where: 'soundsBind.js' },
  { event: 'call.outgoing', sound: 'ringback', where: 'soundMap.js' },
  { event: 'call.connected', sound: 'join', where: 'soundMap.js' },
  { event: 'call.ended', sound: 'leave', where: 'soundMap.js' },
  { event: 'call.busy', sound: 'busy', where: 'soundMap.js' },
  { event: 'call.reconnect', sound: 'reconnect', where: 'soundMap.js' },
  { event: 'call.peer.join', sound: 'peerJoin', where: 'soundMap.js' },
  { event: 'call.peer.leave', sound: 'peerLeave', where: 'soundMap.js' },
  { event: 'call.mic.off', sound: 'muteOn', where: 'soundMap.js' },
  { event: 'call.mic.on', sound: 'muteOff', where: 'soundMap.js' },
  { event: 'call.screen.start', sound: 'screenOn', where: 'soundMap.js' },
  { event: 'call.screen.stop', sound: 'screenOff', where: 'soundMap.js' },
  { event: 'error', sound: 'error', where: 'soundsBind.js' },
  { event: 'invite.accepted', sound: 'invite', where: 'stores/chats-list.js' },
];

/** The sounds of the interface itself: the switch "sounds of clicks" silences them. */
export const CLICK_SOUNDS = ['click', 'tab', 'toggleOn', 'toggleOff', 'open', 'close'];
/** The tunes of calls that ring: the switch "sound of an incoming call" silences them. */
export const RING_SOUNDS = ['ring', 'ringback'];

const BY_EVENT = new Map(SOUND_MAP.map((r) => [r.event, r.sound]));

/** The sound of an event, or null for an event that has none. */
export function soundOf(event) {
  return BY_EVENT.get(event) ?? null;
}

/** Whether a sound may play under the user's switches: all, the volume, the clicks and the ring. */
export function allowed(sound, settings) {
  if (!settings || !settings.enabled || !(settings.volume > 0)) return false;
  if (settings.clicks === false && CLICK_SOUNDS.includes(sound)) return false;
  if (settings.ringtone === false && RING_SOUNDS.includes(sound)) return false;
  return true;
}

/**
 * The event of a click on a button, told by what the button says of itself: { role, checked, expanded, haspopup, label,
 * inTabs, inNav }. A switch is judged by its state before the click.
 */
export function clickEventOf(b = {}) {
  if (b.role === 'switch' || b.role === 'checkbox') return b.checked === 'true' ? 'ui.switch.off' : 'ui.switch.on';
  if (b.role === 'tab' || b.inTabs || b.inNav) return 'ui.tab';
  if (b.haspopup === 'dialog' || b.haspopup === 'menu' || b.expanded === 'false') return 'ui.dialog.open';
  if (b.expanded === 'true' || /^(закрыть|скрыть|close|dismiss)/i.test(b.label || '')) return 'ui.dialog.close';
  return 'ui.button';
}

const memberKey = (m) => (m && typeof m === 'object' ? m.id || m.peer || m.key || JSON.stringify(m) : String(m));

/**
 * The events of a call between two looks at its state: the call connected or ended, the others came and went, the
 * microphone, the screen, the link of the window restored, a call that was asked and not taken, an error.
 */
export function callEvents(prev, next) {
  const out = [];
  if (!prev || !next) return out;
  if (next.connecting && !prev.connecting && !next.inCall) out.push('call.outgoing');
  if (next.inCall && !prev.inCall) out.push('call.connected');
  else if (!next.inCall && prev.inCall) out.push('call.ended');
  else if (!next.inCall && prev.connecting && !next.connecting && !next.error) out.push('call.busy');
  if (next.inCall && prev.inCall) {
    const was = new Set((prev.members || []).map(memberKey));
    const now = new Set((next.members || []).map(memberKey));
    const self = next.self;
    if ([...now].some((k) => !was.has(k) && k !== self)) out.push('call.peer.join');
    if ([...was].some((k) => !now.has(k) && k !== self)) out.push('call.peer.leave');
    if (next.isDeafened !== prev.isDeafened) out.push(next.isDeafened ? 'call.mic.off' : 'call.mic.on');
    else if (next.isMicMuted !== prev.isMicMuted) out.push(next.isMicMuted ? 'call.mic.off' : 'call.mic.on');
    if (next.isScreenSharing && !prev.isScreenSharing) out.push('call.screen.start');
    if (!next.isScreenSharing && prev.isScreenSharing) out.push('call.screen.stop');
    if (next.bridgeRecovering && !prev.bridgeRecovering) out.push('call.reconnect');
  }
  if (next.error && next.error !== prev.error) out.push('error');
  return out;
}

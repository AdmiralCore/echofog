// The whisper of a voice room (docs/protocol/v2/vwhisper.md): the screen's side. The core decides everything that
// matters (the key, the limits, who may whisper to whom, silencing the room's microphone); this module is the
// few pure rules of the screen: how long a press must be held, who is whispering to this node, and what the
// avatar says. Nothing here reads a key or a packet.

/** How long the avatar is held before a whisper starts: a tap or a click on it is not a whisper. */
export const HOLD_MS = 250;

/** The longest whisper the core allows; the screen shows the end a little before it. */
export const WHISPER_MAX_MS = 60_000;

/** An event of the node about a whisper to this node: phase start | end, from the whisperer's call peer. */
export function isWhisperEvent(ev) {
  return !!ev && typeof ev.from === 'string' && ev.from !== '' && (ev.phase === 'start' || ev.phase === 'end');
}

/**
 * The set of peers whispering to this node after an event. A set is kept per call: a whisper that started
 * and one that ended are the only two facts, and an end of a whisper that was never seen changes nothing.
 * At most `max` peers are kept, so a flood of events cannot grow it.
 */
export function reduceWhisperers(cur, ev, max = 8) {
  if (!isWhisperEvent(ev)) return cur;
  const has = cur.includes(ev.from);
  if (ev.phase === 'end') return has ? cur.filter((p) => p !== ev.from) : cur;
  if (has) return cur;
  const next = [...cur, ev.from];
  return next.length > max ? next.slice(next.length - max) : next;
}

/**
 * What a press on an avatar does. 'none' for oneself, for a member that cannot hear whispers, and when this
 * node is muted or deafened; otherwise 'hold' (the screen waits for HOLD_MS before it starts).
 */
export function pressMode({ self, peer, canWhisper, muted, deafened, switchOn }) {
  if (!peer || peer === self || !canWhisper || muted || deafened || switchOn === false) return 'none';
  return 'hold';
}

/** The marker of an avatar: 'to' when this node whispers to it, 'from' when it whispers to this node, '' otherwise. */
export function markerOf(peer, whisperTo, whisperers) {
  if (whisperTo && whisperTo === peer) return 'to';
  if (whisperers.includes(peer)) return 'from';
  return '';
}

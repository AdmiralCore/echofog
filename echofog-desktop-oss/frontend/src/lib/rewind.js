// Going back in a watched stream and cutting a clip (MSG-REWIND-1b, the rewind spec of protocol v2): the pure part of the
// bar and the clip dialog. The core (MSG-REWIND-1a) keeps the buffer, decides where going back lands (on a key
// picture) and refuses an export; this module only turns what it reports into what the bar shows and does.

/** The two steps of the buttons, in seconds. */
export const STEPS = [10, 30];
/** The longest clip, in seconds. */
export const MAX_CLIP = 30;
/** The clip is read for the preview in pieces of this many bytes. */
export const CHUNK = 4 * 1024 * 1024;
/** A clip above this many MiB is said to be big before it is sent. */
const BIG_MB = 50;
/** How long a note "somebody cut a clip" stays on the tile, in milliseconds (a hold, not an animation). */
export const NOTE_HOLD = 8000;

/** A window of a few seconds has nowhere to go back to. */
const MIN_WINDOW = 5;

/** "46 s" or "2 min 14 s": the window as the buffer really is, which on 4K60 is short. */
export function windowText(seconds, t) {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return t('rewind.window.s', { n: s });
  return t('rewind.window.ms', { n: Math.floor(s / 60), s: s % 60 });
}

/** "live", or "−12 s" with the distance the core really went back (it lands on a key picture, not on the asked second). */
export function behindText(st, t) {
  if (!st.rewound) return t('rewind.live');
  return t('rewind.behind', { n: Math.round(st.behindSeconds) });
}

/**
 * What the bar shows. `visible` is whether there is a bar at all; the buttons are on only when the real window
 * holds the step; the clip button is gone when clips are not allowed (the core refuses an export then as well).
 */
export function barModel(st, t) {
  const visible = !!st && !!st.supported && !!st.enabled;
  const win = visible ? st.windowSeconds : 0;
  return {
    visible,
    live: !st.rewound,
    back10: visible && win >= 10,
    back30: visible && win >= 30,
    position: visible && win > 0 ? Math.min(1, Math.round((st.behindSeconds / win) * 1000) / 1000) : 0,
    clip: visible && st.clipsAllowed && win >= 10,
    noClipsNote: visible && !st.clipsAllowed ? t('rewind.noClips') : '',
    window: windowText(win, t),
    behind: behindText(st, t),
  };
}

/**
 * What a press means. `delta` is how many seconds to go back from where the picture is now (negative: toward live).
 * Going further back than the window is the oldest second there is; coming forward past now is live.
 */
export function planSeek(st, delta) {
  if (!st || !st.supported || !st.enabled || st.windowSeconds < MIN_WINDOW) return { kind: 'none' };
  const behind = st.rewound ? st.behindSeconds : 0;
  const target = Math.round(behind + delta);
  if (target <= 0) return st.rewound ? { kind: 'live' } : { kind: 'none' };
  const win = Math.floor(st.windowSeconds);
  if (target > win) return { kind: 'back', back: win, short: true };
  return { kind: 'back', back: target };
}

/** Seconds to go back for a key: left is 10 back, right is 10 toward live; 0 for anything else. */
export function keyDelta(e, focused) {
  if (!focused || !e || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey) return 0;
  const tag = e.target && e.target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (e.target && e.target.isContentEditable)) return 0;
  if (e.key === 'ArrowLeft') return STEPS[0];
  if (e.key === 'ArrowRight') return -STEPS[0];
  return 0;
}

/** Whether the tile has a bar: only the main picture of a stream we watch, where the core keeps a buffer. */
export function showBar(st, { isOwn, watching, focused }) {
  return !!st && !!st.supported && !!st.enabled && !isOwn && !!watching && !!focused;
}

/** The lengths a clip may have, in seconds: 10, 20 and 30, never more than the window holds. */
export function clipLengths(windowSeconds) {
  return [10, 20, 30].filter((n) => n <= Math.min(MAX_CLIP, Math.floor(windowSeconds)));
}

/** The offsets at which a file of this size is read for the preview. */
export function chunkPlan(size) {
  const out = [];
  for (let at = 0; at < size; at += CHUNK) out.push(at);
  return out;
}

/** The size of a clip in words; a big one is said to be big. */
export function sizeNote(bytes, t) {
  const mb = Math.round(bytes / (1024 * 1024));
  return t(mb >= BIG_MB ? 'rewind.sizeBig' : 'rewind.size', { n: mb });
}

/** The text of a refusal of an export; the core says which. */
export function clipRefusal(message, t) {
  const m = String(message || '');
  if (/length is not allowed|1 to 30/i.test(m)) return t('rewind.err.length');
  if (/clips of this stream|clips are off|off in this room/i.test(m)) return t('rewind.err.forbidden');
  if (/switched off/i.test(m)) return t('rewind.err.off');
  if (/nothing is kept/i.test(m)) return t('rewind.err.empty');
  return t('rewind.err.other');
}

/** "Ann cut a clip of 20 s": the note the room gets. The name is the viewer's own view of the sender. */
export function noteText(name, seconds, t) {
  return t('rewind.note', { n: seconds, s: name });
}

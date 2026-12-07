// The stage of a voice room's call, as the screen reads it (STAGE-UI-1, docs/protocol/v2/stage.md).
//
// The core is the judge of who is heard: the screen shows what the node says and never invents a speaker. Everything here is
// pure; the store (stores/stage.store.js) asks the node and calls these.

/** Faces of listeners drawn in the strip; the rest is a count (a room may hold hundreds). */
export const MAX_LISTENER_FACES = 24;

/** The view of the node (StageDTO) is a stage that is running. */
/** In a big call that is not a stage the one who can start it is told so: every microphone there goes to everyone. */
export function suggestStage(view, members) {
  return !!view?.host && !stageOn(view) && (members?.length ?? 0) > 8;
}

export function stageOn(view) {
  return !!view && view.mode === 'stage';
}

/**
 * Splits the people of the call into who is on the stage and who listens. In an open call (or when the node has told nothing)
 * everybody is on the stage of the screen. In a stage the speakers are the roster's and the hosts' devices; the order is the call's.
 */
export function splitRoom(members, view) {
  const list = Array.isArray(members) ? members : [];
  if (!stageOn(view)) return { speakers: [...list], listeners: [] };
  const on = new Set(Array.isArray(view.speakers) ? view.speakers : []);
  for (const h of view.hosts || []) for (const d of h.devices || []) on.add(d);
  const speakers = [];
  const listeners = [];
  for (const m of list) (on.has(m) ? speakers : listeners).push(m);
  return { speakers, listeners };
}

/** The device of an account that is in the call: the first of its devices among the members; '' when none is. */
export function deviceIn(devices, members) {
  if (!Array.isArray(devices) || !Array.isArray(members)) return '';
  return devices.find((d) => members.includes(d)) || '';
}

function inCall(list, members) {
  const out = [];
  for (const m of list || []) {
    const peer = deviceIn(m.devices, members);
    if (peer) out.push({ account: m.account, peer });
  }
  return out;
}

/** The host's queue of hands, first raised first, of people that are in the call; empty for anybody who is not a host. */
export function handQueue(view, members) {
  return view && view.host ? inCall(view.hands, members) : [];
}

/** The members that cannot be on the stage (no signing key, an older app), for a host to see and remove. */
export function withoutList(view, members) {
  return view && view.host ? inCall(view.without, members) : [];
}

/** host | speaker | listener | waiting (a stage with no roster yet) | open (no stage). */
export function myStanding(view) {
  if (!stageOn(view)) return 'open';
  if (view.host) return 'host';
  if (view.speaker) return 'speaker';
  return view.waiting ? 'waiting' : 'listener';
}

const YOU = { given: 'call.stage.given', taken: 'call.stage.taken', waiting: 'call.stage.waiting' };
/** The i18n key of what the node tells the person whose own state changed ("callyou"); '' for anything else. */
export function youKey(phase) {
  return YOU[phase] || '';
}

/** The row of the "More" menu that turns the room's stage on or off: what it offers depends on the room's switch (off only when it is
 *  explicitly false), and the id carries the switch name the menu's handler already understands. */
export function stageSwitchItem(switches, t) {
  const off = !!switches && switches.stage === false;
  return { id: 'sw:stage', icon: 'users', label: off ? t('call.switch.stage.on') : t('call.switch.stage.off') };
}

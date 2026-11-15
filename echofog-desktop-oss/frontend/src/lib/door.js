// The door of a voice room (MSG-KNOCK-1): what the screen knows about knocks, as a pure state that the
// "calldoor" events of the call bus move. There is no refusal in it: a knock that is not answered is
// dismissed on this screen only, and the knocker is told nothing.

/** At most this many knockers are listed at once. */
export const DOOR_LIMIT = 16;
/** The node allows one knock per twenty seconds. */
export const KNOCK_EVERY_MS = 20_000;
/** How long the "let in" scene stays before it goes. */
export const ADMITTED_SHOW_MS = 2500;
/** The phases of a "calldoor" event: the first two reach an opener, the others the knocker. */
export const DOOR_PHASES = ['knock', 'cancel', 'waiting', 'admitted', 'closed'];

/** A call whose ID starts with "d1." is a door call. */
export function isDoorCall(callId) {
  return typeof callId === 'string' && callId.startsWith('d1.');
}

/** An empty door of the call. */
export function newDoor(base = {}) {
  return { group: base.group || '', room: base.room || '', callId: base.callId || '', role: '', status: 'idle', knockAt: 0, pending: [], peer: base.peer || null };
}

/** The list of knockers with a new one (the same person once, the newest last, at most DOOR_LIMIT). */
export function addKnocker(pending, node, at) {
  const rest = pending.filter((k) => k.node !== node);
  const next = [...rest, { node, at }];
  return next.length > DOOR_LIMIT ? next.slice(next.length - DOOR_LIMIT) : next;
}

/** The list without a knocker. */
export function dropKnocker(pending, node) {
  return pending.filter((k) => k.node !== node);
}

/** The door after an event of the bus; `now` is in ms. */
export function doorReduce(door, ev, now = Date.now()) {
  if (!ev || !DOOR_PHASES.includes(ev.phase)) return door;
  const cur = door || newDoor({ group: ev.group, room: ev.room, callId: ev.callId });
  const base = { ...cur, callId: cur.callId || ev.callId || '' };
  switch (ev.phase) {
    case 'knock':
      if (!ev.from) return door;
      return { ...base, role: base.role || 'opener', pending: addKnocker(base.pending, ev.from, Math.floor(now / 1000)) };
    case 'cancel':
      if (!door) return door;
      return { ...base, pending: dropKnocker(base.pending, ev.from) };
    case 'waiting':
      return { ...base, role: 'knocker', status: 'waiting', knockAt: now };
    case 'admitted':
      return { ...base, role: 'knocker', status: 'admitted' };
    case 'closed':
      return { ...base, role: 'knocker', status: 'closed' };
    default:
      return door;
  }
}

/** Seconds until the next knock may go (0 when it may). */
export function knockWaitLeft(door, now = Date.now()) {
  if (!door || !door.knockAt) return 0;
  return Math.max(0, Math.ceil((door.knockAt + KNOCK_EVERY_MS - now) / 1000));
}

/** Whether the knocker's door scene is on screen. */
export function doorOutside(door) {
  return !!door && door.role === 'knocker' && (door.status === 'waiting' || door.status === 'closed' || door.status === 'admitted');
}

// ---- which rooms start closed (a convenience of this device, never an input of any check)

const CLOSED_KEY = 'echofog.closedRooms';

function readClosed(storage) {
  try { return JSON.parse((storage || localStorage).getItem(CLOSED_KEY) || '{}') || {}; } catch (_) { return {}; }
}

/** Whether this device starts the room's call with a door. The setting is only the default of the starter's own
 *  device: it changes no call that is going on, and nothing on the wire reads it. */
export function closedDefault(group, room, storage) {
  return !!readClosed(storage)[`${group}/${room}`];
}

/** Marks a room as one this device starts with a door (or not). */
export function setClosedDefault(group, room, on, storage) {
  const all = readClosed(storage);
  if (on) all[`${group}/${room}`] = 1; else delete all[`${group}/${room}`];
  try { (storage || localStorage).setItem(CLOSED_KEY, JSON.stringify(all)); } catch (_) { /* not kept */ }
}

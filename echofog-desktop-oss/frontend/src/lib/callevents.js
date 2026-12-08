// The screen's one bus of call events (CALL-EVENTS-1, docs/protocol/v2/call-events.md §9).
//
// The node tells the screen what happened in the call as group events ("callthrow", "callcfg", and later
// the kinds of other types). Nothing but this module reads those kinds: they enter the bus here, and the
// effects (the throw, and the ones to come) subscribe to a type by name. An effect never reads the node's
// events itself, so a new type is a row of the registry below, a subscriber, and no other branch.

import { DOOR_PHASES } from './door.js';
import { cardFrom } from './dice.js';

/** The types of the registry that the screen knows: the node's group event kind and the room switch. */
export const EVENT_TYPES = {
  throw: { screen: 'callthrow', switch: 'throw' },
  door: { screen: 'calldoor' }, // the door of a voice room: no room switch, only who knocks and the answer
  scrawl: { screen: 'callscrawl', switch: 'scrawl' },
  danmaku: { screen: 'calldanmaku', switch: 'danmaku' },
  whisper: { screen: 'callwhisper', switch: 'whisper' }, // vwhisper.md: the node's event to the target only
  dice: { screen: 'calldice', switch: 'dice' }, // a fair roll: the node does it, the screen draws it (dice.js)
  clip: { screen: 'callclip', switch: 'clip' }, // a clip of a stream was cut (MSG-REWIND-1b); the switch turns clips off
  snap: { screen: 'callsnap', switch: 'snap' }, // a snapshot of the tiles was taken (MSG-BOOTH-1); the switch turns the booth off
  stage: { screen: 'callstage', switch: 'stage' }, // the mode and the speakers of a stage (stage.md §8); the switch ends the stage and forbids a new one
  hand: { screen: 'callhand' }, // a hand raised or lowered: to hosts only
  you: { screen: 'callyou' }, // the word was given or taken, or the stage is awaited: to the one whose state changed
};

/** The room switches of the registry. */
export const SWITCHES = ['throw', 'scrawl', 'danmaku', 'dice', 'whisper', 'clip', 'snap', 'stage'];

const SCREEN_TYPE = Object.fromEntries(Object.entries(EVENT_TYPES).map(([type, v]) => [v.screen, type]));

/** A bus: effects subscribe by type; one that fails does not stop the others. */
export function createBus() {
  const subs = new Map();
  return {
    on(type, fn) {
      if (!subs.has(type)) subs.set(type, new Set());
      subs.get(type).add(fn);
      return () => subs.get(type)?.delete(fn);
    },
    emit(type, ev) {
      for (const fn of [...(subs.get(type) || [])]) {
        try { fn(ev); } catch (err) { console.warn('call event effect failed:', err); }
      }
    },
  };
}

/** The bus of this screen. */
export const callBus = createBus();

/** Only the switches of the registry, only booleans. */
function switchesOf(ev) {
  const out = {};
  const given = ev && typeof ev.switches === 'object' && ev.switches ? ev.switches : {};
  for (const name of SWITCHES) if (typeof given[name] === 'boolean') out[name] = given[name];
  // the first version of the screen read the throw switch from `throws`
  if (typeof ev.throws === 'boolean' && !('throw' in out)) out.throw = ev.throws;
  return out;
}

/**
 * The event of the bus a group event of the node makes, or null when it is not an ephemeral event of the
 * registry (a message, the start of a call, a type this screen does not know).
 */
export function fromGroupEvent(ev) {
  if (!ev || typeof ev !== 'object' || typeof ev.kind !== 'string') return null;
  const base = { group: ev.groupId || '', room: ev.room || '', callId: ev.callId || '' };
  if (ev.kind === 'callcfg') return { type: 'cfg', ...base, switches: switchesOf(ev) };
  const type = SCREEN_TYPE[ev.kind];
  if (type === 'throw') {
    if (!ev.throw || !ev.target) return null;
    return { type, group: base.group, room: base.room, from: ev.from || '', callId: base.callId, throw: ev.throw, target: ev.target };
  }
  if (type === 'door') {
    if (!DOOR_PHASES.includes(ev.phase)) return null;
    return { type, ...base, from: ev.from || '', phase: ev.phase };
  }
  if (type === 'scrawl') {
    const s = ev.scrawl;
    if (!s || !Array.isArray(s.points) || s.points.length === 0) return null;
    return {
      type, group: base.group, room: base.room, from: ev.from || '', callId: base.callId,
      color: Number.isInteger(s.color) ? s.color : 2, width: s.width || 2, points: s.points.map((p) => ({ t: p.t | 0, x: p.x | 0, y: p.y | 0 })),
    };
  }
  if (type === 'whisper') {
    if (!ev.from || (ev.phase !== 'start' && ev.phase !== 'end')) return null;
    return { type, ...base, from: ev.from, phase: ev.phase };
  }
  if (type === 'danmaku') {
    const d = ev.danmaku;
    if (!d || typeof d.text !== 'string' || !d.text) return null;
    return { type, group: base.group, room: base.room, from: ev.from || '', callId: base.callId, text: d.text, tone: d.tone || '' };
  }
  if (type === 'dice') {
    const d = cardFrom(ev.dice);
    if (!d) return null;
    return { type, ...base, from: ev.from || '', dice: ev.dice };
  }
  if (type === 'clip') {
    const seconds = Number(ev.clipSeconds) | 0;
    if (typeof ev.clipStream !== 'string' || !ev.clipStream || seconds < 1 || seconds > 30) return null;
    return { type, ...base, from: ev.from || '', stream: ev.clipStream, seconds };
  }
  if (type === 'snap') {
    const tiles = ev.snapTiles;
    if (!Number.isInteger(tiles) || tiles < 1 || tiles > 36) return null;
    return { type, ...base, from: ev.from || '', tiles };
  }
  if (type === 'stage') {
    if (ev.mode !== 'open' && ev.mode !== 'stage') return null;
    const speakers = Array.isArray(ev.speakers) ? ev.speakers.filter((x) => typeof x === 'string' && /^[0-9a-f]{64}$/.test(x)).slice(0, 16) : [];
    return { type, ...base, mode: ev.mode, epoch: Number(ev.epoch) | 0, speakers };
  }
  if (type === 'hand') {
    if (!ev.from) return null;
    return { type, ...base, from: ev.from, up: ev.up === true };
  }
  if (type === 'you') {
    if (ev.phase !== 'given' && ev.phase !== 'taken' && ev.phase !== 'waiting') return null;
    return { type, ...base, phase: ev.phase };
  }
  return null;
}

/** Gives a group event to the bus; reports whether it was an event of the registry. */
export function dispatchGroupEvent(ev, bus = callBus) {
  const e = fromGroupEvent(ev);
  if (!e) return false;
  bus.emit(e.type, e);
  return true;
}

/** Appends to a list that holds at most max items, newest last: what an effect draws at once is bounded. */
export function boundedPush(list, item, max) {
  const next = [...list, item];
  return next.length > max ? next.slice(next.length - max) : next;
}

/** The i18n key of the label that turns a room switch on or off (part: 'on' | 'off'). */
export function switchKey(name, part) {
  if (name === 'throw') return part === 'on' ? 'call.throw.enable' : 'call.throw.disable'; // as the first version
  return `call.switch.${name}.${part}`;
}

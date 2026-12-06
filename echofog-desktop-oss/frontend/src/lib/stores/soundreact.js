import { writable, get } from 'svelte/store';
import { App } from '../api.js';
import { soundSettings, playEvent } from '../sounds.js';
import { me } from './session.js';
import { messages, activeId, muted } from './chats.js';
import { soundFor, soundOk, newReactions, createGate, mayPlay, MAX_BYTES, PACK_TTL_MS } from '../soundreact.js';

// Sound reactions (the soundreact spec of protocol v2). The player listens to the open chat's messages: a reaction that is
// new since the last look, with an emoji that has a sound in the group's set, may play it. The limits are the receiver's.

const KEY = 'echofog.soundreact';

function load() {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || '{}');
    return { reactions: v.reactions !== false };
  } catch (_) {
    return { reactions: true };
  }
}

/** { reactions }: the switch of the sounds of reactions (the general sound switch is `soundSettings.enabled`). */
export const reactionSoundSettings = writable(load());
reactionSoundSettings.subscribe((v) => {
  try { localStorage.setItem(KEY, JSON.stringify(v)); } catch (_) { /* private mode */ }
});

/** The sounds of the groups, by group id: { at, list }. */
const packs = new Map();
const gate = createGate();
let ctx = null;
const decoded = new Map(); // key -> AudioBuffer or null (refused)
const DECODED_MAX = 64;

/** The sounds of a group (read again when older than PACK_TTL_MS). */
export async function packOf(groupId, now = Date.now()) {
  const hit = packs.get(groupId);
  if (hit && now - hit.at < PACK_TTL_MS) return hit.list;
  let list = [];
  try {
    list = await App.ChatSounds({ kind: 'group', id: groupId });
  } catch (_) { /* no set: ordinary reactions */ }
  packs.set(groupId, { at: now, list: Array.isArray(list) ? list : [] });
  return packs.get(groupId).list;
}

/** Forget a group's cached set (after the manager changed it). */
export function forgetPack(groupId) {
  packs.delete(groupId);
}

function audioContext() {
  if (!ctx && typeof AudioContext !== 'undefined') ctx = new AudioContext();
  return ctx;
}

const bytesOf = (b64) => {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
};

/** Decodes a sound and checks it again: a file that does not decode or is too long gives null. */
async function decode(s) {
  const key = `${s.emoji}\u0000${s.audio.length}\u0000${s.audio.slice(0, 32)}`;
  if (decoded.has(key)) return decoded.get(key);
  let buf = null;
  const c = audioContext();
  try {
    if (c && s.audio.length <= Math.ceil((MAX_BYTES * 4) / 3) + 4) {
      const raw = bytesOf(s.audio);
      const audio = await c.decodeAudioData(raw.buffer.slice(0));
      if (soundOk({ bytes: raw.length, seconds: audio.duration })) buf = audio;
    }
  } catch (_) { buf = null; }
  if (decoded.size >= DECODED_MAX) decoded.delete(decoded.keys().next().value);
  decoded.set(key, buf);
  return buf;
}

/** Plays one sound of a reaction if the rules allow it; returns whether it played. */
export async function playReaction(groupId, emoji, by, { now = Date.now(), chatId = '' } = {}) {
  const state = {
    all: get(soundSettings).enabled,
    reactions: get(reactionSoundSettings).reactions,
    visible: typeof document === 'undefined' || document.visibilityState === 'visible',
    focused: typeof document === 'undefined' || document.hasFocus(),
    dnd: get(muted).has(chatId),
  };
  if (!mayPlay(state)) return false;
  const s = soundFor(await packOf(groupId, now), emoji);
  if (!s) return false;
  const token = gate.admit(by, now);
  if (!token) return false;
  const buf = await decode(s);
  const c = audioContext();
  if (!buf || !c) { gate.done(by, token); return false; }
  try {
    if (c.state === 'suspended') await c.resume();
    const src = c.createBufferSource();
    const gain = c.createGain();
    gain.gain.value = get(soundSettings).volume;
    src.buffer = buf;
    src.connect(gain).connect(c.destination);
    src.onended = () => gate.done(by, token);
    src.start();
    return true;
  } catch (_) {
    gate.done(by, token);
    return false;
  }
}

/** Starts listening to the open chat; returns the function that stops it. */
export function bindReactionSounds() {
  let chat = '';
  let seen = null; // id -> reactions, null until the history of this chat has been looked at
  let first = true;
  const stopId = activeId.subscribe((id) => { chat = id; seen = null; first = true; });
  const stop = messages.subscribe((list) => {
    if (!chat.startsWith('g:')) { seen = null; return; }
    const next = new Map(list.map((m) => [m.id, m.reactions || []]));
    if (seen === null || first) {
      // the first look at a chat is its history: nothing plays
      first = false;
      if (list.length) seen = next;
      return;
    }
    const self = get(me)?.id;
    const group = chat.slice(2);
    for (const [id, reactions] of next) {
      if (!seen.has(id)) continue; // a message that came in with its reactions is not a new reaction
      for (const r of newReactions(seen.get(id), reactions)) {
        const mine = r.by === self;
        // a reaction with a sound of the group plays it; any other new reaction of someone else has a soft sound of its own
        playReaction(group, r.emoji, mine ? 'self' : r.by, { chatId: chat }).then((played) => {
          if (!played && !mine && !get(muted).has(chat)) playEvent('chat.reaction', { quiet: true });
        });
      }
    }
    seen = next;
  });
  return () => { stopId(); stop(); };
}

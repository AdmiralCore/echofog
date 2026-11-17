import { writable } from 'svelte/store';
import { readSet } from '../avatarlive.js';

// The screen state of the live avatars (MSG-AVA-1): the viewer switches and the sets of the members of the groups
// whose calls are on the screen. It sends only the pictures of the member own set, when the member sets them.

const app = () => (typeof window !== 'undefined' && window.go?.main?.App) || {};
const KEY = 'echofog.avatarLive';
const KEY_STREAM = 'echofog.avatarOverStream';

function flag(key, fallback) {
  try {
    const v = localStorage.getItem(key);
    return v === null ? fallback : v !== '0';
  } catch (_) {
    return fallback;
  }
}
function keep(key, v) {
  try { localStorage.setItem(key, v ? '1' : '0'); } catch (_) { /* private mode */ }
}

/** The viewer switch: on by default; off shows the ordinary avatar for everybody. */
export const liveAvatarsOn = writable(flag(KEY, true));
liveAvatarsOn.subscribe((v) => keep(KEY, v));
export const liveAvatarsReadSwitch = () => flag(KEY, true);

/** "Avatar over a stream" (the PNGtuber corner): off by default. */
export const avatarOverStream = writable(flag(KEY_STREAM, false));
avatarOverStream.subscribe((v) => keep(KEY_STREAM, v));

/** group id -> { node id -> set } (sets that passed readSet). */
export const avatarSets = writable({});
const asked = new Set();

/** Reads the sets of a group from the node (once, then on the node "avatar" events). */
export async function loadAvatarSets(group, api = app()) {
  if (!group || typeof api.GroupAvatars !== 'function') return;
  let list = [];
  try { list = (await api.GroupAvatars(group)) || []; } catch (_) { list = []; }
  const by = {};
  for (const d of list) {
    const s = readSet(d);
    if (s && s.node) by[s.node] = s;
  }
  avatarSets.update((cur) => ({ ...cur, [group]: by }));
}

export function ensureAvatarSets(group, api = app()) {
  if (!group || asked.has(group)) return;
  asked.add(group);
  loadAvatarSets(group, api);
}

/** The node says a pose of a group changed. */
export function avatarEvent(ev) {
  if (ev && ev.kind === 'avatar' && ev.groupId) loadAvatarSets(ev.groupId);
}

/**
 * Sets the poses (base64 pictures, '' takes a slot away) of this member in the groups. `current` is what each group
 * has now (group -> six base64): a slot that is the same is not sent, because the log keeps every record and each
 * author has a limit of them. A group that refuses is reported and does not stop the others.
 */
export async function publishPoses(api, groups, poses, current = {}) {
  const failed = [];
  for (const group of groups) {
    for (let slot = 0; slot < poses.length; slot++) {
      if ((current[group]?.[slot] || '') === (poses[slot] || '')) continue;
      try {
        await api.GroupAvatarPose(group, slot, poses[slot] || '');
      } catch (e) {
        failed.push({ group, slot, message: String(e?.message || e) });
        break;
      }
    }
  }
  for (const g of groups) if (!failed.some((f) => f.group === g)) await loadAvatarSets(g, api);
  return { failed };
}
